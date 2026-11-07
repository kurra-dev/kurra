package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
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
// credential. name and version are the module's own spelling
// ("github.com/Azure/x", "v1.0.0-RC1"), the one every gate and control keys
// on; the adapter writes the wire spelling.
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
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Go, modulePath, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "go mirror deny lookup failed", "module", modulePath, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this module path is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Go)}, den.Status, reservedNameMessage("module", modulePath))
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

// goHideBlocked leaves the versions the blocklist blocks out of a version
// list, and reports hidden when the one version @latest or a query answers is
// blocked, which reads as nothing found. art is the module as the downloads
// judge it.
func goHideBlocked(ctx context.Context, gw *cache.Gateway, principal auth.Principal, art registry.Artifact, metaPath string, res cache.MetadataResponse) (cache.MetadataResponse, bool) {
	art.Path = ""
	if metaPath == "@v/list" {
		var versions []string
		for _, v := range strings.Split(string(res.Body), "\n") {
			if v = strings.TrimSpace(v); v != "" {
				versions = append(versions, v)
			}
		}
		mark, _ := BlocklistMarks(ctx, gw, principal, art, versions)
		if mark == nil {
			return res, false
		}
		var kept []string
		for _, v := range versions {
			if mark(v) == "" {
				kept = append(kept, v)
			}
		}
		res.Body = []byte(strings.Join(kept, "\n"))
		if len(kept) > 0 {
			res.Body = append(res.Body, '\n')
		}
		return res, false
	}
	var info struct {
		Version string `json:"Version"`
	}
	if json.Unmarshal(res.Body, &info) != nil || info.Version == "" {
		return res, false
	}
	mark, _ := BlocklistMarks(ctx, gw, principal, art, []string{info.Version})
	return res, mark != nil && mark(info.Version) != ""
}

// serveGoMirrorMeta live-proxies module's @latest (a single version's .info
// JSON), @v/list (a newline-separated version list) or the .info of a version
// query (a branch, a commit) — whichever metaPath the handler matched —
// through the gateway: credentialed with the registry's own upstream
// credential, rate-limited against the upstream's own budget, coalesced, and
// served stale when the upstream is down. None of these documents contains
// upstream URLs, so there is nothing to rewrite, and none is stored: the
// answer to a query moves.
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
	art := goMirrorArtifact(reg, modulePath, "", metaPath)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	// A block on the whole module refuses its version lists too. These
	// documents name no version, so a block on one version does not apply.
	if err := deps.Gateway.CheckBlocklist(c.Request.Context(), principal, art); err != nil {
		handleFetchError(c, deps, art, err)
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
	contentType := "text/plain; charset=utf-8"
	if strings.HasSuffix(metaPath, ".info") {
		contentType = "application/json; charset=utf-8"
	}
	if res.StatusCode == http.StatusOK && deps.Gateway.HasBlocklist() {
		var hidden bool
		if res, hidden = goHideBlocked(c.Request.Context(), deps.Gateway, principal, art, metaPath, res); hidden {
			c.String(http.StatusNotFound, "not found")
			return
		}
	}
	writeGoMetadata(c, art, res, contentType)
}

// serveGoMirrorContent serves a version's .info, .mod or .zip through the
// cache from the registry's own upstream. module and version arrive escaped
// by the go tool (uppercase as "!"+lowercase); the artifact carries the
// module's own spelling, and the object key stays in the escaped one so two
// modules that differ only in case never share an object. Upstream 404 and
// 410 are relayed as themselves: they are the only statuses a GOPROXY list
// falls through on.
func serveGoMirrorContent(c *gin.Context, deps Deps, reg registries.Registry, escapedModule, escapedVersion, ext string) {
	principal := PrincipalFrom(c)
	modulePath, ok := goUnescapeModule(escapedModule)
	if !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	version, err := module.UnescapeVersion(escapedVersion)
	if err != nil {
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
	art := goMirrorArtifact(reg, modulePath, version, ext)
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	art.StorageKey = registries.MirrorPrefix(reg) + gomodreg.ObjectKey(reg.ID, modulePath, version, ext)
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
