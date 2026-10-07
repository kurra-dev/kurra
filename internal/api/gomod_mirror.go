package api

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	gomodreg "github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// goSumDBBaseURL, when set, replaces "https://"+host as the place a checksum
// database is fetched from (tests only).
var goSumDBBaseURL func(host string) string

// goMirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key and carrying the registry's own upstream
// credential.
func goMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "go",
		Name:                 name,
		Version:              version,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// goMirrorAdapter builds the adapter for reg's own upstream. The URL was
// validated when the registry was written and again at dial time by the
// upstream HTTP client.
func goMirrorAdapter(deps Deps, reg registries.Registry) (*gomodreg.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	return gomodreg.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient), true
}

// checkGoMirrorDenied refuses (the denial's status, plain text: the go
// command prints the body) a module path the organisation's hosted
// registries reserve or the tenant has ever hosted, and reports whether the
// request may continue. modulePath is the unescaped path. It runs before any
// cache or upstream access, so a copy cached earlier, or a stale list, is not
// served either. A failed lookup refuses too (502). The reason does not say
// which registry or tenant reserved the path. golang.org/toolchain is never
// refused: the go command downloads its toolchains through the proxy.
func checkGoMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, modulePath string) bool {
	if deps.MirrorDenier == nil || reservations.IsGoToolchain(modulePath) {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, registries.Go, modulePath, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "go mirror deny lookup failed", "module", modulePath, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this module path is reserved")
		return false
	}
	if den.Denied {
		c.String(den.Status, "module %q is reserved by a hosted registry and is not served by mirror registries", modulePath)
		return false
	}
	return true
}

// goMetadataFailed answers a metadata fetch that produced no response. A
// configured credential that cannot be resolved is its own message; neither
// case reaches the client as anything but a 502, so the go command reports
// the proxy as unavailable rather than the module as missing.
func goMetadataFailed(c *gin.Context, art registry.Artifact, err error) {
	if errors.Is(err, cache.ErrCredentialUnavailable) {
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
		return
	}
	slog.WarnContext(c.Request.Context(), "go upstream fetch failed", "name", art.Name, "path", art.Path, "err", err)
	c.String(http.StatusBadGateway, "upstream unavailable")
}

// writeGoMetadata answers with a live-proxied document. 404 and 410 are
// relayed as themselves, the only statuses a GOPROXY list moves on from. An
// upstream 401 or 403 is kurra's own credential being refused, and relaying
// it would tell the go command its own token is bad, so it is a 502 like any
// other failure.
func writeGoMetadata(c *gin.Context, art registry.Artifact, res cache.MetadataResponse, defaultType string) {
	switch res.StatusCode {
	case http.StatusOK:
		setStaleHeaders(c, res)
		ct := res.ContentType
		if ct == "" {
			ct = defaultType
		}
		c.Data(http.StatusOK, ct, res.Body)
	case http.StatusNotFound, http.StatusGone:
		c.String(res.StatusCode, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "go upstream refused the request",
			"name", art.Name, "path", art.Path, "tenant_id", PrincipalFrom(c).TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "go upstream answered unexpectedly", "name", art.Name, "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// serveGoMirrorMeta live-proxies module's @latest (a single version's .info
// JSON) or @v/list (a newline-separated version list) — whichever metaPath
// the handler matched — through the gateway: credentialed with the
// registry's own upstream credential, rate-limited against the upstream's
// own budget, coalesced, and served stale when the upstream is down. Neither
// document contains upstream URLs, so there is nothing to rewrite.
func serveGoMirrorMeta(c *gin.Context, deps Deps, reg registries.Registry, escapedModule, metaPath string) {
	principal := PrincipalFrom(c)
	modulePath, ok := goUnescapeModule(escapedModule)
	if !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if !checkGoMirrorDenied(c, deps, principal, reg, modulePath) {
		return
	}
	art := goMirrorArtifact(reg, escapedModule, "", metaPath)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	adapter, ok := goMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		goMetadataFailed(c, art, err)
		return
	}
	if res.StatusCode == http.StatusOK {
		if f := newListingFilter(c.Request.Context(), deps, principal, art, adapter); f.Active() {
			var hidden bool
			res, hidden = goFilterMeta(c, f, art, res)
			if hidden {
				c.String(http.StatusNotFound, "not found")
				return
			}
		}
	}
	writeGoMetadata(c, art, res, "text/plain; charset=utf-8")
}

// goFilterMeta hides too-new versions from a 200 @v/list or @latest. A list
// is rewritten in res; hidden is true when @latest names a hidden version
// (the go command then falls back to the filtered list). The listings carry
// no times, so they are resolved through f; any failure serves res as it came
// and leaves the download gate to refuse.
func goFilterMeta(c *gin.Context, f *listingFilter, art registry.Artifact, res cache.MetadataResponse) (cache.MetadataResponse, bool) {
	esc := func(v string) string {
		if e, err := module.EscapeVersion(v); err == nil {
			return e
		}
		return v
	}
	switch art.Path {
	case "@v/list":
		versions := gomodreg.ListVersions(res.Body)
		if len(versions) == 0 {
			return res, false
		}
		escaped := make([]string, len(versions))
		for i, v := range versions {
			escaped[i] = esc(v)
		}
		byEscaped := f.Times(escaped)
		if c.Request.Context().Err() != nil {
			return res, false
		}
		times := make(map[string]time.Time, len(versions))
		for i, v := range versions {
			times[v] = byEscaped[escaped[i]]
		}
		body, changed := gomodreg.FilterList(res.Body, func(v string, at time.Time) bool { return f.Hides(esc(v), at) }, times)
		if changed {
			res.Body = body
		}
	case "@latest":
		version, at, ok := gomodreg.LatestInfo(res.Body)
		if !ok {
			slog.WarnContext(c.Request.Context(), "go @latest not filtered: unreadable body", "name", art.Name)
			return res, false
		}
		if at.IsZero() {
			at = f.Times([]string{esc(version)})[esc(version)]
		}
		return res, f.Hides(esc(version), at)
	}
	return res, false
}

// serveGoMirrorContent serves a version's .info, .mod or .zip through the
// cache from the registry's own upstream. module and version are already
// escaped by the go tool (uppercase as "!"+lowercase) and are passed through
// as-is to the upstream and into the cache key, never re-escaped. Upstream
// 404 and 410 are relayed as themselves: they are the only statuses a
// GOPROXY list falls through on.
func serveGoMirrorContent(c *gin.Context, deps Deps, reg registries.Registry, escapedModule, version, ext string) {
	principal := PrincipalFrom(c)
	modulePath, ok := goUnescapeModule(escapedModule)
	if !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if !checkGoMirrorDenied(c, deps, principal, reg, modulePath) {
		return
	}
	adapter, ok := goMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	art := goMirrorArtifact(reg, escapedModule, version, ext)
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	art.StorageKey = registries.StoragePrefix(reg.ID) + art.CacheKey()
	class := registries.RouteMetadata
	if ext == "zip" {
		class = registries.RouteArtifact
	}
	serveArtifactWithAdapter(c, deps, art, adapter, class, http.StatusNotFound, http.StatusGone)
}

// goSumDBTile matches a checksum database tile request, tile/H/L/N with N
// split into three-digit groups (x001/234) and an optional partial-tile
// width. L is a level, or "data" for the record tiles.
// https://go.dev/ref/mod#checksum-database
var goSumDBTile = regexp.MustCompile(`^tile/[0-9]{1,2}/(?:[0-9]{1,2}|data)/(?:x[0-9]{3}/)*[0-9]{3}(?:\.p/[0-9]{1,3})?$`)

// goSumDBRequest reports whether req (the path under sumdb/<name>/) is one
// the checksum database protocol defines. For a lookup, modulePath is the
// unescaped module path being looked up, which the deny list applies to.
func goSumDBRequest(req string) (modulePath string, ok bool) {
	switch {
	case req == "supported" || req == "latest":
		return "", true
	case goSumDBTile.MatchString(req):
		return "", true
	}
	lookup, found := strings.CutPrefix(req, "lookup/")
	if !found {
		return "", false
	}
	escaped, version, found := strings.Cut(lookup, "@")
	if !found || strings.Contains(version, "/") {
		return "", false
	}
	modulePath, ok = goUnescapeModule(escaped)
	if !ok {
		return "", false
	}
	v, err := module.UnescapeVersion(version)
	if err != nil || module.CanonicalVersion(v) != v {
		return "", false
	}
	return modulePath, true
}

// serveGoSumDB proxies the public checksum databases for clients that cannot
// reach them, under sumdb/<name>/ as the go command asks its proxies
// (https://go.dev/ref/mod#module-proxy). "supported" is answered here; the
// other requests are live-proxied, credential-free and served stale when the
// database is down. The go command asks the database even for a toolchain
// download, so a tenant whose clients have no direct egress needs this route.
// A lookup of a module path the deny list covers is refused like its module
// files.
func serveGoSumDB(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	host, req, ok := strings.Cut(rest, "/")
	if !ok || !slices.Contains(gomodreg.SumDBHosts, host) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	modulePath, ok := goSumDBRequest(req)
	if !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	principal := PrincipalFrom(c)
	// A "@" cannot occur in a module path, so no module's cache key can be
	// this one. The artifact carries no credential reference: the database
	// is public.
	art := registry.Artifact{Ecosystem: "go", Name: "@sumdb/" + host, Path: req, RegistryID: reg.ID}
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	if req == "supported" {
		c.String(http.StatusOK, "")
		return
	}
	if modulePath != "" && !checkGoMirrorDenied(c, deps, principal, reg, modulePath) {
		return
	}
	adapter := gomodreg.NewSumDB(host, deps.UpstreamHTTPClient)
	if goSumDBBaseURL != nil {
		adapter.BaseURL = goSumDBBaseURL(host)
	}
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		goMetadataFailed(c, art, err)
		return
	}
	defaultType := "text/plain; charset=utf-8"
	if strings.HasPrefix(req, "tile/") {
		defaultType = "application/octet-stream"
	}
	writeGoMetadata(c, art, res, defaultType)
}
