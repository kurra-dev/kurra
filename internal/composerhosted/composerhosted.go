// Package composerhosted implements api.ComposerHosted — a tenant's own
// published Composer packages, served for exactly one tenant-configured
// internal/composerupstream.Upstream row (the one with Kind=="published").
// Composer has no fixed mirror to fall through to for such a row:
// internal/api/composer.go dispatches every request against it here, so
// ServePath owns writing every response itself (including 404s for an
// unknown package/version). See docs/composer/README.md.
//
// Real Composer has no client-initiated push protocol at all — a
// private repo is just a document Satis/private Packagist regenerates
// from a set of stored packages — so the write side (RegisterRoutes,
// below) is a genuine /api/v1 admin upload endpoint, not an ecosystem
// adapter route.
package composerhosted

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage"
)

// composerPublishedEcosystem scopes a tenant's own published packages'
// storage keys away from the opaque-token-fetched mirror dist ecosystem
// ("composer"), even though content-addressing alone would usually be
// enough.
const composerPublishedEcosystem = "composer-published"

// packageNamePattern is Composer's own package-name grammar
// (vendor/name, each segment lowercase alphanumeric with optional
// single "_"/"-"/"." separators) — see
// https://getcomposer.org/doc/04-schema.md#name.
var packageNamePattern = regexp.MustCompile(`^[a-z0-9]([_.-]?[a-z0-9]+)*/[a-z0-9]([_.-]?[a-z0-9]+)*$`)

// Handler implements api.ComposerHosted against a Store,
// composerupstream.Store (to verify an upstream is actually
// Kind=="published" and owned by the calling tenant), Gateway (for zip
// storage), and Entitlement (to gate the admin upload route).
type Handler struct {
	Store             composerpackage.Store
	ComposerUpstreams composerupstream.Store
	Gateway           *cache.Gateway
	Usage             usage.Store
	Entitlement       entitlement.Checker
}

var _ api.ComposerHosted = (*Handler)(nil)

// HostedNames implements api.ComposerHosted.
func (e *Handler) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	return e.Store.HostedNames(ctx, tenantID, names)
}

// ServePath dispatches repoRelativePath across a published upstream's
// three shapes — see the package doc and api.ComposerHosted's doc for why
// this is one method rather than three shadow-checked ones.
func (e *Handler) ServePath(c *gin.Context, principal auth.Principal, upstreamID, slug, repoRelativePath string) bool {
	switch {
	case repoRelativePath == "packages.json":
		e.serveRoot(c, slug)
		return true
	case strings.HasPrefix(repoRelativePath, "p2/") && strings.HasSuffix(repoRelativePath, ".json"):
		e.serveP2(c, principal, upstreamID, slug, repoRelativePath)
		return true
	case strings.HasPrefix(repoRelativePath, "files/"):
		e.serveFile(c, principal, upstreamID, repoRelativePath)
		return true
	default:
		return false
	}
}

// serveRoot writes the repo-root packages.json — a tenant's own
// published repo never needs an inline package list (see the package
// doc: a real Composer 2.x client only ever fetches metadata-url for a
// package it actually requires), just the metadata-url template
// pointing back at this same upstream's own p2 route.
func (e *Handler) serveRoot(c *gin.Context, slug string) {
	c.JSON(http.StatusOK, gin.H{
		"packages":     gin.H{},
		"metadata-url": api.SelfBaseURL(c) + "/composer/" + slug + "/p2/%package%.json",
	})
}

// serveP2 builds and serves a p2/{vendor}/{package}[~dev].json document
// from Store rows — server-built from Store rows on every read, never a
// durably-cached blob, same posture as npm's packument/Cargo's sparse
// index. The "~dev" and plain variants are served identically (every
// uploaded version, regardless of stability) — real Packagist splits
// dev-branch versions into the "~dev" variant and tagged/stable versions
// into the plain one; kurra doesn't model that distinction (see
// docs/composer/README.md).
func (e *Handler) serveP2(c *gin.Context, principal auth.Principal, upstreamID, slug, repoRelativePath string) {
	rest := strings.TrimSuffix(strings.TrimPrefix(repoRelativePath, "p2/"), ".json")
	rest = strings.TrimSuffix(rest, "~dev")
	vendor, name, ok := strings.Cut(rest, "/")
	if !ok || vendor == "" || name == "" {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}

	ctx := c.Request.Context()
	versions, err := e.Store.ListVersions(ctx, principal.TenantID, upstreamID, vendor, name)
	if errors.Is(err, composerpackage.ErrNotFound) {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "composer published-package lookup failed", "vendor", vendor, "name", name, "err", err)
		c.String(http.StatusInternalServerError, "package lookup failed")
		return
	}

	base := api.SelfBaseURL(c) + "/composer/" + slug + "/files/" + vendor + "/" + name + "/"
	entries := make([]map[string]any, len(versions))
	for i, v := range versions {
		normalizedVersion, ok := normalizeVersion(v.Version)
		if !ok {
			normalizedVersion = v.Version
		}
		entry := make(map[string]any, len(v.ComposerJSON)+3)
		for k, val := range v.ComposerJSON {
			entry[k] = val
		}
		entry["version"] = v.Version
		entry["version_normalized"] = normalizedVersion
		entry["dist"] = gin.H{
			"type": "zip",
			"url":  base + v.Version + ".zip",
			// Deliberately no "shasum": that field is Composer's own
			// sha1-of-download integrity check — kurra only computes a
			// sha256 (ContentDigest, for its own storage key), and
			// handing that back under the "shasum" key would make a
			// real client's sha1 comparison fail every download rather
			// than simply skip verification the way an absent key does.
			"time": v.CreatedAt.UTC().Format("2006-01-02T15:04:05-0700"),
		}
		entries[i] = entry
	}

	c.JSON(http.StatusOK, gin.H{"packages": gin.H{vendor + "/" + name: entries}})
}

// serveFile serves a stored package zip through the cache. path is
// "files/{vendor}/{package}/{version}.zip" — the same shape serveP2
// builds dist.url from.
func (e *Handler) serveFile(c *gin.Context, principal auth.Principal, upstreamID, path string) {
	rest := strings.TrimSuffix(strings.TrimPrefix(path, "files/"), ".zip")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 {
		c.String(http.StatusNotFound, "unknown composer file")
		return
	}
	vendor, name, version := parts[0], parts[1], parts[2]

	ctx := c.Request.Context()
	if _, err := e.Store.GetVersion(ctx, principal.TenantID, upstreamID, vendor, name, version); err != nil {
		c.String(http.StatusNotFound, "unknown composer package version")
		return
	}

	art := registry.Artifact{Ecosystem: composerPublishedEcosystem, UpstreamID: upstreamID, Name: vendor + "/" + name, Version: version, Path: "zip"}
	rc, err := e.Gateway.GetDirect(ctx, principal, art)
	if err != nil {
		c.String(http.StatusNotFound, "package zip not found")
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "composer published package zip copy interrupted", "vendor", vendor, "name", name, "version", version, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, principal.TenantID, composerPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// RegisterRoutes registers the admin-API upload endpoint for a tenant's
// own published Composer packages. Unlike Cargo/npm/Maven/NuGet/PyPI,
// this is a genuine /api/v1 admin route, not an ecosystem adapter route
// — Composer has no public write protocol at all; see the package doc.
func RegisterRoutes(admin *gin.RouterGroup, store composerpackage.Store, composerUpstreams composerupstream.Store, gateway *cache.Gateway, entitlementChecker entitlement.Checker) {
	packages := admin.Group("/tenants/:tenant_id/composer-upstreams/:upstream_id/packages")
	packages.POST("",
		api.RequireAdminPermission(rbac.PermissionComposerPackagesWrite),
		uploadHandler(store, composerUpstreams, gateway, entitlementChecker))
}

// @Summary		Upload a tenant's own published Composer package
// @Description	Requires the `admin` role on `tenant_id`, a license that includes hosted
// @Description	registries for the organization, and an upstream_id naming one of the
// @Description	tenant's own Composer upstreams with kind "published". Multipart form:
// @Description	"version" (e.g. "1.2.3"), "zip" (the package source, a zip with
// @Description	composer.json at its root or exactly one directory deep — the same layout
// @Description	a GitHub archive download or `composer archive` produces).
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"Composer upstream ID"
// @Success		201	{object}	object	"{ok: true}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid version/zip"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: not licensed"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: upstream is not a published upstream"
// @Router			/api/v1/tenants/{tenant_id}/composer-upstreams/{upstream_id}/packages [post]
func uploadHandler(store composerpackage.Store, composerUpstreams composerupstream.Store, gateway *cache.Gateway, entitlementChecker entitlement.Checker) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}
		upstreamID := c.Param("upstream_id")

		orgID := api.PrincipalFrom(c).OrganizationID
		licensed, err := entitlementChecker.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
		if err != nil {
			api.WriteInternalError(c, err, "entitlement lookup")
			return
		}
		if !licensed {
			api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted Composer package publishing is not licensed for this organization")
			return
		}

		up, err := composerUpstreams.GetUpstream(c.Request.Context(), tenantID, upstreamID)
		if errors.Is(err, composerupstream.ErrNotFound) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "upstream_id does not reference an existing Composer upstream for this tenant",
				api.FieldError{Field: "upstream_id", Message: "must reference an existing Composer upstream owned by this tenant"})
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "composer upstream lookup")
			return
		}
		if up.Kind != composerupstream.KindPublished {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "upstream is not configured as a published (self-hosted) repository",
				api.FieldError{Field: "upstream_id", Message: "must reference an upstream with kind \"published\""})
			return
		}

		version := c.Request.FormValue("version")
		if version == "" {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "missing \"version\" form field")
			return
		}

		file, _, err := c.Request.FormFile("zip")
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("missing \"zip\" form field: %v", err))
			return
		}
		defer func() { _ = file.Close() }()

		zipBytes, err := io.ReadAll(file)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("read zip: %v", err))
			return
		}

		composerJSON, err := extractComposerJSON(zipBytes)
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("invalid package zip: %v", err))
			return
		}

		if _, ok := normalizeVersion(version); !ok {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("version %q is not a valid Composer version", version))
			return
		}

		name, _ := composerJSON["name"].(string)
		if !packageNamePattern.MatchString(name) {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, fmt.Sprintf("composer.json \"name\" is missing or not a valid vendor/name: %q", name))
			return
		}
		vendor, pkgName, _ := strings.Cut(name, "/")

		sum := sha256.Sum256(zipBytes)
		principal := api.PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: composerPublishedEcosystem, UpstreamID: upstreamID, Name: name, Version: version, Path: "zip"}

		v := composerpackage.Version{
			Version:       version,
			ComposerJSON:  composerJSON,
			ContentDigest: hex.EncodeToString(sum[:]),
			SizeBytes:     int64(len(zipBytes)),
		}
		// The version row is the claim: the zip is written
		// only once it's held, so a duplicate or a concurrent loser gets 409
		// before touching storage and nothing here ever deletes a key another
		// upload owns. PutFromBytes overwrites any orphan of an earlier
		// failed attempt.
		storeZip := func(ctx context.Context) error {
			return gateway.PutFromBytes(ctx, principal, art, zipBytes)
		}
		if _, _, err := store.PutVersion(c.Request.Context(), tenantID, upstreamID, vendor, pkgName, v, storeZip); err != nil {
			if errors.Is(err, composerpackage.ErrVersionExists) {
				api.WriteError(c, http.StatusConflict, api.CodeConflict, "cannot publish over the previously published version")
				return
			}
			if api.IsBucketNotConfigured(err) {
				api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeConflict, api.BucketNotConfiguredMessage)
				return
			}
			api.WriteInternalError(c, err, "publish composer package")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"ok": true})
	}
}

// extractComposerJSON scans zipBytes for a "composer.json" entry at its
// root or exactly one directory deep (a GitHub archive download or
// `composer archive` both wrap everything in one top-level directory;
// a Satis-style flat zip has it at the root) and returns it parsed.
// Prefers the shallowest match if more than one somehow exists.
func extractComposerJSON(zipBytes []byte) (map[string]any, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}

	var best *zip.File
	bestDepth := -1
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !strings.HasSuffix(name, "composer.json") {
			continue
		}
		base := name
		if i := strings.LastIndex(name, "/"); i >= 0 {
			base = name[i+1:]
		}
		if base != "composer.json" {
			continue
		}
		depth := strings.Count(name, "/")
		if depth > 1 {
			continue // deeper than one directory down — not the package's own manifest
		}
		if best == nil || depth < bestDepth {
			best, bestDepth = f, depth
		}
	}
	if best == nil {
		return nil, errors.New("no composer.json found at the zip root or one directory deep")
	}

	rc, err := best.Open()
	if err != nil {
		return nil, fmt.Errorf("open composer.json: %w", err)
	}
	defer func() { _ = rc.Close() }()

	content, err := io.ReadAll(rc)
	if err != nil {
		return nil, fmt.Errorf("read composer.json: %w", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("parse composer.json: %w", err)
	}
	return doc, nil
}

var (
	versionPattern   = regexp.MustCompile(`(?i)^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:\.(\d+))?(?:[._-]?(stable|beta|b|rc|alpha|a|patch|pl|p)(?:[.-]?(\d+))?)?(?:-dev)?$`)
	branchDevPattern = regexp.MustCompile(`(?i)^(\d+)\.x-dev$`)
)

// normalizeVersion converts a Composer version string to the
// version_normalized form real clients compare on: numeric parts padded
// to four ("1.0.0" -> "1.0.0.0"), a stability suffix canonicalized
// ("1.0.0-b2" -> "1.0.0.0-beta2", "stable" dropped), "dev-<branch>"
// passed through, "N.x-dev" -> "N.9999999.9999999.9999999-dev". ok is
// false for anything else — kurra rejects such a version at upload
// rather than serving a document Composer would silently refuse to match
// (found against a real composer: version_normalized == version breaks
// exact-version resolution).
func normalizeVersion(v string) (string, bool) {
	if strings.HasPrefix(strings.ToLower(v), "dev-") && len(v) > 4 {
		return v, true
	}
	if m := branchDevPattern.FindStringSubmatch(v); m != nil {
		return m[1] + ".9999999.9999999.9999999-dev", true
	}
	m := versionPattern.FindStringSubmatch(v)
	if m == nil {
		return "", false
	}
	parts := []string{m[1], "0", "0", "0"}
	for i := 2; i <= 4; i++ {
		if m[i] != "" {
			parts[i-1] = m[i]
		}
	}
	out := strings.Join(parts, ".")
	switch strings.ToLower(m[5]) {
	case "", "stable":
	case "alpha", "a":
		out += "-alpha" + m[6]
	case "beta", "b":
		out += "-beta" + m[6]
	case "rc":
		out += "-RC" + m[6]
	case "patch", "pl", "p":
		out += "-patch" + m[6]
	}
	if strings.HasSuffix(strings.ToLower(v), "-dev") {
		out += "-dev"
	}
	return out, true
}
