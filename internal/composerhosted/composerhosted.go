// Package composerhosted serves the Composer registries of kind hosted: kurra
// is the origin for the packages uploaded to them, and a miss is a 404, never
// a fetch from Packagist. Handler satisfies api.ComposerHosted.
//
// Real Composer has no client-initiated push protocol at all — a private
// repository is just a document Satis or private Packagist regenerates from a
// set of stored packages — so the write side (RegisterRoutes) is an /api/v1
// admin upload endpoint, not an ecosystem route. See docs/composer/README.md.
package composerhosted

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// composerPublishedEcosystem is the ecosystem name uploaded packages carry in
// the catalog and usage records, distinct from the mirror's "composer".
const composerPublishedEcosystem = "composer-published"

// Handler serves hosted Composer registries from a Store, a Gateway (for zip
// storage) and Usage (for metering).
type Handler struct {
	Store   composerpackage.Store
	Gateway *cache.Gateway
	Usage   usage.Store
	// Entitlement gates the upload route behind
	// entitlement.FeatureHostedRegistry. Reads never check it, so a lapsed
	// organization keeps serving what it uploaded. Required: a nil
	// Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// MaxUploadBytes caps the package zip; 0 means
	// config.DefaultComposerMaxUploadBytes.
	MaxUploadBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the URLs in
	// generated documents are built on it, never on the request's Host.
	BaseURL string
}

var _ api.ComposerHosted = (*Handler)(nil)

func (e *Handler) maxZipBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultComposerMaxUploadBytes
}

// HostedNames implements api.ComposerHosted.
func (e *Handler) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	return e.Store.HostedNames(ctx, tenantID, names)
}

// lookupFailed answers a store error with a 502 and never falls back to a
// mirror.
func lookupFailed(c *gin.Context, what string, err error) {
	slog.WarnContext(c.Request.Context(), "composer hosted lookup failed", "what", what, "err", err)
	c.String(http.StatusBadGateway, "lookup failed")
}

// ServePath dispatches repoRelativePath, the part of the request path after
// the registry's own prefix, to what a hosted registry serves: packages.json,
// a p2 package document or a stored zip. It reports false for any other path,
// and the caller answers 404.
func (e *Handler) ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) bool {
	switch {
	case repoRelativePath == "packages.json":
		e.serveRoot(c, reg)
		return true
	case strings.HasPrefix(repoRelativePath, "p2/") && strings.HasSuffix(repoRelativePath, ".json"):
		e.serveP2(c, reg, repoRelativePath)
		return true
	case strings.HasPrefix(repoRelativePath, "files/"):
		e.serveFile(c, reg, repoRelativePath)
		return true
	default:
		return false
	}
}

// serveRoot writes the repository's packages.json. A hosted repository never
// needs an inline package list (a real Composer 2 client only ever fetches
// metadata-url for a package it requires), just the metadata-url template
// pointing back at this registry's own p2 route.
func (e *Handler) serveRoot(c *gin.Context, reg registries.Registry) {
	c.JSON(http.StatusOK, gin.H{
		"packages":     gin.H{},
		"metadata-url": api.RegistryPublicURL(c, e.BaseURL, reg) + "/p2/%package%.json",
	})
}

// zipArtifact is the gateway artifact for an uploaded package zip: its key is
// derived from the content digest, under the registry's storage prefix.
func zipArtifact(reg registries.Registry, name, version, digest string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  composerPublishedEcosystem,
		Name:       name,
		Version:    version,
		Path:       "zip",
		StorageKey: composerpackage.BlobKey(reg.ID, digest),
	}
}

// serveP2 builds and serves a p2/{vendor}/{package}[~dev].json document from
// Store rows, on every read and never from a cached blob. As on Packagist,
// the plain document holds the tagged versions and the "~dev" one the branch
// versions; a document with no version is a 404, which Composer treats as
// "none". Every version entry is the package's own composer.json with the
// version, version_normalized, dist and time fields kurra owns merged over it.
func (e *Handler) serveP2(c *gin.Context, reg registries.Registry, repoRelativePath string) {
	rest := strings.TrimSuffix(strings.TrimPrefix(repoRelativePath, "p2/"), ".json")
	dev := strings.HasSuffix(rest, "~dev")
	rest = strings.TrimSuffix(rest, "~dev")
	vendor, name, ok := strings.Cut(rest, "/")
	if !ok || vendor == "" || name == "" || strings.Contains(name, "/") {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}

	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, vendor, name)
	if errors.Is(err, composerpackage.ErrNotFound) {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}
	if err != nil {
		lookupFailed(c, "p2 "+vendor+"/"+name, err)
		return
	}

	base := api.RegistryPublicURL(c, e.BaseURL, reg) + "/files/" + vendor + "/" + name + "/"
	entries := make([]map[string]any, 0, len(versions))
	for _, v := range versions {
		if v.Dev != dev {
			continue
		}
		entry := make(map[string]any, len(v.ComposerJSON)+5)
		for k, val := range v.ComposerJSON {
			entry[k] = val
		}
		// The zip is the only thing kurra serves; a source URL of the
		// package's own would send a client elsewhere.
		delete(entry, "source")
		dist := gin.H{"type": "zip", "url": base + v.Version + ".zip"}
		if v.ContentSHA1 != "" {
			dist["shasum"] = v.ContentSHA1
		}
		entry["name"] = vendor + "/" + name
		entry["version"] = v.Version
		entry["version_normalized"] = v.VersionKey
		entry["dist"] = dist
		entry["time"] = v.CreatedAt.UTC().Format("2006-01-02T15:04:05+00:00")
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		c.String(http.StatusNotFound, "unknown composer package")
		return
	}

	c.JSON(http.StatusOK, gin.H{"packages": gin.H{vendor + "/" + name: entries}})
}

// serveFile serves a stored package zip through the gateway. path is
// "files/{vendor}/{package}/{version}.zip", the shape serveP2 builds dist.url
// from; a version can itself contain a slash (dev-feature/x).
func (e *Handler) serveFile(c *gin.Context, reg registries.Registry, path string) {
	rest, ok := strings.CutSuffix(strings.TrimPrefix(path, "files/"), ".zip")
	parts := strings.SplitN(rest, "/", 3)
	if !ok || len(parts) != 3 {
		c.String(http.StatusNotFound, "unknown composer file")
		return
	}
	vendor, name, version := parts[0], parts[1], parts[2]

	ctx := c.Request.Context()
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, vendor, name, version)
	switch {
	case errors.Is(err, composerpackage.ErrNotFound):
		c.String(http.StatusNotFound, "unknown composer package version")
		return
	case err != nil:
		lookupFailed(c, "file "+vendor+"/"+name+"@"+version, err)
		return
	}

	rc, err := e.Gateway.GetDirect(ctx, api.PrincipalFrom(c), zipArtifact(reg, vendor+"/"+name, version, v.ContentDigest))
	switch {
	case api.IsBucketNotConfigured(err):
		c.String(api.BucketNotConfiguredStatus, api.BucketNotConfiguredMessage)
		return
	case errors.Is(err, storage.ErrNotFound):
		// A ready row whose zip is missing is damage, not an absent package.
		slog.ErrorContext(ctx, "composer hosted zip missing for a ready version", "package", vendor+"/"+name, "version", version)
		c.String(http.StatusBadGateway, "package zip unavailable")
		return
	case err != nil:
		slog.WarnContext(ctx, "composer hosted zip read failed", "package", vendor+"/"+name, "version", version, "err", err)
		c.String(http.StatusBadGateway, "package zip unavailable")
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Length", strconv.FormatInt(v.SizeBytes, 10))
	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(ctx, "composer hosted zip copy interrupted", "package", vendor+"/"+name, "version", version, "err", copyErr)
	}
	if err := e.Usage.RecordRequest(ctx, reg.TenantID, composerPublishedEcosystem, n, true); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}
