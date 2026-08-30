package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/npmpackage"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/npm"
)

const npmUpstream = "https://registry.npmjs.org"

// npmPublishedEcosystem scopes a tenant's own published packages' storage
// keys away from the registry.npmjs.org mirror's ("npm") — the two are
// never meant to collide, but content-addressing alone doesn't guarantee
// that across two entirely different trust origins for the same nominal
// package name. See internal/npmpackage's package doc.
const npmPublishedEcosystem = "npm-published"

// npmUpstreamSettingsKey is the tenancy.EffectiveSettings key a tenant's
// own private npm upstream URL lives under — see resolveNpmAdapter and
// cache.ResolveFetchMode's "New settings key" pattern
// (the architecture doc's "Extending cachegate" section).
const npmUpstreamSettingsKey = "npm_upstream_url"

// withNpmAuth requires a bearer token — npm's own _authToken convention.
func withNpmAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, bearerToken)
}

// npmHandler serves the npm registry protocol's read side. See
// the architecture doc for why the mirror's metadata is proxied+rewritten
// rather than cached, and docs/npm/README.md for the tenant-published-vs-
// mirror split this now makes on every request.
//
// @Summary		npm registry protocol
// @Description	A tenant's own published package (see PUT), if one exists by this
// @Description	name; otherwise package metadata (live-proxied from registry.npmjs.org
// @Description	or a tenant's configured private upstream, dist.tarball URLs rewritten
// @Description	to point back here) when pkg has no "/-/" tarball segment, or a tarball
// @Description	fetch (cached, for the mirror; direct, for a published package) when it
// @Description	does. pkg captures the whole remaining path — it's not a single path
// @Description	segment.
// @Tags			npm
// @Security		BearerAuth
// @Param			pkg	path	string	true	"Package name, or name/-/tarball for a tarball fetch"
// @Success		200	{object}	object	"npm package metadata document, or tarball bytes"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/npm/{pkg} [get]
func npmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
		principal := principalFrom(c)

		if strings.HasPrefix(pkgPath, "-/package/") {
			name, tag, ok := parseNpmDistTagsPath(pkgPath)
			if !ok {
				c.String(http.StatusNotFound, "not found")
				return
			}
			if tag != "" {
				c.String(http.StatusNotFound, "not found") // GET of one dist-tag isn't a real npm route
				return
			}
			listNpmDistTagsHandler(c, deps, principal, name)
			return
		}

		if name, tarball, ok := strings.Cut(pkgPath, "/-/"); ok {
			serveNpmTarball(c, deps, principal, name, tarball)
			return
		}

		serveNpmMetadata(c, deps, principal, pkgPath)
	}
}

// serveNpmTarball serves a tarball fetch: from a tenant's own published
// package if one exists by this name, otherwise the registry.npmjs.org
// (or configured private upstream) mirror, cache-through as before.
func serveNpmTarball(c *gin.Context, deps Deps, principal auth.Principal, name, tarball string) {
	ctx := c.Request.Context()

	if deps.NpmPackages != nil {
		_, err := deps.NpmPackages.GetPackage(ctx, principal.TenantID, name)
		switch {
		case err == nil:
			art := registry.Artifact{Ecosystem: npmPublishedEcosystem, Name: name, Path: tarball}
			rc, err := deps.Gateway.GetDirect(ctx, principal, art)
			if err != nil {
				c.String(http.StatusNotFound, "tarball not found")
				return
			}
			defer func() { _ = rc.Close() }()

			n, copyErr := io.Copy(c.Writer, rc)
			if copyErr != nil {
				slog.WarnContext(ctx, "npm published tarball copy interrupted", "name", name, "err", copyErr)
			}
			if err := deps.Usage.RecordRequest(ctx, principal.TenantID, principal.ProjectID, npmPublishedEcosystem, n, true); err != nil {
				slog.WarnContext(ctx, "usage record failed", "err", err)
			}
			return
		case !errors.Is(err, npmpackage.ErrNotFound):
			slog.WarnContext(ctx, "npm published-package lookup failed", "name", name, "err", err)
			// Fall through to the mirror rather than failing the request
			// outright over a lookup error.
		}
	}

	adapter, _ := resolveNpmAdapter(ctx, deps, principal.TenantID)
	if adapter == nil {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}
	serveArtifactWithAdapter(c, deps, registry.Artifact{Ecosystem: "npm", Name: name, Path: tarball}, adapter)
}

// serveNpmMetadata serves a metadata GET: a tenant's own published
// package's packument if one exists by this name, otherwise the mirror's
// (Gateway.FetchMetadataLive), through whichever upstream this tenant is
// configured to use — see resolveNpmAdapter.
func serveNpmMetadata(c *gin.Context, deps Deps, principal auth.Principal, name string) {
	if deps.NpmPackages != nil {
		pkg, err := deps.NpmPackages.GetPackage(c.Request.Context(), principal.TenantID, name)
		if err == nil {
			servePublishedPackument(c, deps, principal, pkg)
			return
		}
		if !errors.Is(err, npmpackage.ErrNotFound) {
			slog.WarnContext(c.Request.Context(), "npm published-package lookup failed", "name", name, "err", err)
			// Fall through to the mirror rather than failing the request
			// outright over a lookup error.
		}
	}

	adapter, upstreamBase := resolveNpmAdapter(c.Request.Context(), deps, principal.TenantID)
	if adapter == nil {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	art := registry.Artifact{Ecosystem: "npm", Name: name}
	statusCode, body, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "npm metadata fetch failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	if statusCode != http.StatusOK {
		c.Data(statusCode, "application/json", body)
		return
	}

	rewritten, err := rewriteNpmTarballURLs(body, c, upstreamBase)
	if err != nil {
		// Fall back to the unmodified upstream body rather than failing
		// the request outright over a rewrite issue.
		rewritten = body
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// resolveNpmAdapter returns the *npm.Adapter this tenant's mirror
// requests should fetch through — a tenant's own configured private npm
// registry (npmUpstreamSettingsKey), or the shared default pointed at
// registry.npmjs.org if none is configured or the settings lookup fails
// — along with that adapter's upstream base URL (for
// rewriteNpmTarballURLs; the tarball leg doesn't need it). The default
// adapter is Registry's registered singleton, shared across every tenant
// exactly as before this existed; a configured upstream gets its own
// *npm.Adapter built per request instead, for the same reason
// registry/oci.Adapter is constructed per-request rather than registered
// once — see cache.Gateway.FetchWithAdapter's doc comment. Returns (nil,
// "") only if npm has no registered adapter at all (misconfiguration).
func resolveNpmAdapter(ctx context.Context, deps Deps, tenantID string) (*npm.Adapter, string) {
	def, _ := deps.Registry.Adapter("npm")
	defAdapter, _ := def.(*npm.Adapter)

	settingsResolver := deps.Gateway.Settings
	if settingsResolver == nil {
		return defAdapter, npmUpstream
	}
	settings, err := settingsResolver.EffectiveSettings(ctx, tenantID)
	if err != nil {
		return defAdapter, npmUpstream
	}
	upstreamURL, ok := settings[npmUpstreamSettingsKey].(string)
	if !ok || upstreamURL == "" {
		return defAdapter, npmUpstream
	}
	upstreamURL = strings.TrimSuffix(upstreamURL, "/")
	return &npm.Adapter{Upstream: upstreamURL, Client: http.DefaultClient}, upstreamURL
}

// rewriteNpmTarballURLs points every version's dist.tarball at cachegate's
// own npm route instead of upstreamBase (registry.npmjs.org, or a
// tenant's configured private upstream — see resolveNpmAdapter).
func rewriteNpmTarballURLs(body []byte, c *gin.Context, upstreamBase string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := selfBaseURL(c) + "/npm/"

	if versions, ok := doc["versions"].(map[string]any); ok {
		for _, v := range versions {
			version, ok := v.(map[string]any)
			if !ok {
				continue
			}
			dist, ok := version["dist"].(map[string]any)
			if !ok {
				continue
			}
			tarball, ok := dist["tarball"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(tarball, upstreamBase+"/"); found {
				dist["tarball"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}

// servePublishedPackument builds and serves the npm packument for a
// tenant's own published package — the write-path equivalent of the
// mirror's live-proxied metadata document, but built from
// internal/npmpackage rather than fetched from anywhere.
func servePublishedPackument(c *gin.Context, deps Deps, principal auth.Principal, pkg npmpackage.Package) {
	versions, err := deps.NpmPackages.ListVersions(c.Request.Context(), principal.TenantID, pkg.Name)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "npm list published versions failed", "name", pkg.Name, "err", err)
		c.String(http.StatusInternalServerError, "list versions failed")
		return
	}

	base := selfBaseURL(c)
	versionsDoc := make(map[string]any, len(versions))
	for _, v := range versions {
		manifest := maps.Clone(v.Manifest)
		if manifest == nil {
			manifest = map[string]any{}
		}
		manifest["name"] = pkg.Name
		manifest["version"] = v.Version
		manifest["_id"] = pkg.Name + "@" + v.Version
		manifest["dist"] = npmDistObject(base, pkg.Name, v.Version, v)
		if v.Deprecated != "" {
			manifest["deprecated"] = v.Deprecated
		} else {
			delete(manifest, "deprecated")
		}
		versionsDoc[v.Version] = manifest
	}

	distTags := pkg.DistTags
	if distTags == nil {
		distTags = map[string]string{}
	}

	c.JSON(http.StatusOK, gin.H{
		"_id":       pkg.Name,
		"name":      pkg.Name,
		"dist-tags": distTags,
		"versions":  versionsDoc,
		"_rev":      npmFakeRev,
	})
}

// npmDistObject builds a published version's "dist" object — always
// server-derived from the actual stored tarball bytes (see
// internal/npmpackage.Version's doc comment), never the client-declared
// values a publish payload sent.
func npmDistObject(selfBase, name, version string, v npmpackage.Version) map[string]any {
	return map[string]any{
		"shasum":    v.Shasum,
		"integrity": v.Integrity,
		"tarball":   selfBase + "/npm/" + name + "/-/" + npmTarballFilename(name, version),
	}
}

// npmTarballFilename mirrors registry.npmjs.org's own convention: the
// scope, if any, is dropped from the filename itself (only the URL path
// carries it) — "@myorg/foo" version "1.0.0" is "foo-1.0.0.tgz".
func npmTarballFilename(name, version string) string {
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base + "-" + version + ".tgz"
}
