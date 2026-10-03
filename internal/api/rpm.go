package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
)

// withRPMAuth requires a token as the HTTP Basic password — the
// baseurl=https://user:pass@host/... convention a real dnf/yum client
// sends for a private repository (the same embedded-userinfo convention
// apt's own sources.list uses).
//
// Every 401 carries `WWW-Authenticate: Basic realm="kurra"`: libdnf sends
// credentials only after it has been challenged.
func withRPMAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, basicPasswordToken, basicChallenge)
}

// registerRPMRoutes mounts the yum/dnf repository layout under
// /rpm/<slug>/: every request is authenticated with the HTTP Basic password,
// then resolved to one of the tenant's RPM registries (404 for an unknown or
// removed slug), then served by that registry's kind. Errors are plain text.
// Nothing is registered without Deps.RegistryResolver.
func registerRPMRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/rpm/:slug",
		withRPMAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.RPM, "slug", asText),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a path is
	// answered by the slug lookup instead of a trailing-slash redirect.
	h := rpmHandler(deps)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		g.Handle(method, "", h)
		g.Handle(method, "/*path", h)
	}
}

// rpmIsRepomd reports whether a repodata/-relative path is repomd.xml or
// its detached GPG signature repomd.xml.asc — the small, mutable index a real
// dnf/yum client verifies everything else against, unlike every other file
// under repodata/ (checksum-named, content-addressed and immutable).
func rpmIsRepomd(path string) bool {
	return path == "repodata/repomd.xml" || path == "repodata/repomd.xml.asc"
}

// rpmParsePackageFilename splits a package filename
// (name-version-release.arch.rpm) into Name/Version for
// registry.Artifact. RPM's separator is "-" throughout, and Name may itself
// contain "-". RPM packaging policy forbids "-" in Version and Release
// instead (Name is the only field allowed to have it), so splitting from the
// right on "-" twice — once for Release, once for Version — unambiguously
// recovers Name. ok is false for anything that isn't a plain .rpm with at
// least name-version-release, in which case the caller still proxies the
// file, just without one.
func rpmParsePackageFilename(path string) (name, version string, ok bool) {
	filename := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		filename = path[i+1:]
	}
	if !strings.HasSuffix(filename, ".rpm") {
		return "", "", false
	}

	// Strip the arch segment (the last "."-separated component, e.g.
	// "x86_64", "noarch", "src").
	nvr := strings.TrimSuffix(filename, ".rpm")
	dot := strings.LastIndex(nvr, ".")
	if dot <= 0 {
		return "", "", false
	}
	nvr = nvr[:dot]

	dash := strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", false
	}
	release := nvr[dash+1:]
	nvr = nvr[:dash]

	dash = strings.LastIndex(nvr, "-")
	if dash <= 0 {
		return "", "", false
	}
	nvrName, ver := nvr[:dash], nvr[dash+1:]
	if nvrName == "" || ver == "" || release == "" {
		return "", "", false
	}
	return nvrName, ver + "-" + release, true
}

// rpmHandler serves the yum/dnf repository of the resolved registry: the path
// after the slug is the repository-relative path a real client's baseurl
// produces verbatim. A hosted registry answers from the packages uploaded to
// it, and a miss is a 404 that never reaches an upstream. A mirror proxies its
// upstream: repodata/repomd.xml[.asc] is live-proxied, and every other
// repodata/ file and every package file is cache-through, immutable once
// published. See docs/rpm/README.md.
//
// @Summary		yum/dnf repository protocol
// @Description	path is the repository-relative path after the registry slug. A hosted
// @Description	registry answers repodata/repomd.xml (with ETag), repodata/repomd.xml.asc and
// @Description	repodata/repomd.xml.key (with tenant signing), the checksum-named
// @Description	repodata/{sha256}-{primary,filelists,other}.xml.gz files and
// @Description	Packages/{name}-{version}-{release}.{arch}.rpm from what was uploaded to it;
// @Description	with tenant signing nothing is served until the first signature is accepted.
// @Description	A mirror live-proxies repodata/repomd.xml[.asc], never cached, and serves every
// @Description	other repodata/ file and package file cache-through.
// @Tags			rpm
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"repository-relative path"
// @Success		200	{object}	object	"repomd.xml bytes, or the requested repodata/package file"
// @Failure		400	{string}	string	"invalid rpm path"
// @Failure		404	{string}	string	"unknown registry or unrecognized route"
// @Failure		405	{string}	string	"HEAD on a mirror"
// @Failure		502	{string}	string	"upstream or storage unavailable"
// @Router			/rpm/{slug}/{path} [get]
// @Router			/rpm/{slug}/{path} [head]
func rpmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.Trim(c.Param("path"), "/")
		if rest == "" || strings.Contains(rest, "..") {
			c.String(http.StatusBadRequest, "invalid rpm path")
			return
		}
		reg := RegistryFrom(c)

		if reg.Kind == registries.KindHosted {
			if deps.RPMHosted == nil || !deps.RPMHosted.ServePath(c, reg, rest) {
				c.String(http.StatusNotFound, "unknown rpm route")
			}
			return
		}
		if c.Request.Method == http.MethodHead {
			c.Header("Allow", "GET")
			c.String(http.StatusMethodNotAllowed, "a mirror serves GET requests only")
			return
		}
		serveRPMMirror(c, deps, reg, rest)
	}
}

// rpmMirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key, stored under the registry's prefix and carrying
// the registry's own upstream credential.
func rpmMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	art := registry.Artifact{
		Ecosystem:            "rpm",
		Name:                 name,
		Version:              version,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
	art.StorageKey = registries.StoragePrefix(reg.ID) + art.CacheKey()
	return art
}

// serveRPMMirror serves rest, the path after the slug, from the mirror reg.
func serveRPMMirror(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	adapter := rpmregistry.New(reg.UpstreamURL)
	// Built per request, unlike every centrally-registered ecosystem
	// (cmd/kurra sets Client on those directly).
	if deps.UpstreamHTTPClient != nil {
		adapter.Client = deps.UpstreamHTTPClient
	}

	switch {
	case rpmIsRepomd(rest):
		rpmProxyMetadata(c, deps, adapter, rpmMirrorArtifact(reg, "", "", rest))
	case rest == "repodata" || strings.HasPrefix(rest, "repodata/"):
		serveArtifactWithAdapter(c, deps, rpmMirrorArtifact(reg, "", "", rest), adapter)
	default:
		name, version, _ := rpmParsePackageFilename(rest)
		serveArtifactWithAdapter(c, deps, rpmMirrorArtifact(reg, name, version, rest), adapter)
	}
}

// rpmProxyMetadata live-proxies repodata/repomd.xml[.asc] through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited against
// the same per-upstream budget as a package download, coalesced — with
// no caching, same never-durably-cached posture as apt's Release/
// InRelease (see aptProxyMetadata). This is the one path in this handler
// carrying a real trust root a client verifies (repomd.xml's GPG
// signature, and every other repodata/ file against the checksums it
// names): kurra passes these bytes through exactly as upstream sent them
// and is not a party to that verification — see
// docs/rpm/README.md.
func rpmProxyMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		if errors.Is(err, cache.ErrCredentialUnavailable) {
			logCredentialUnavailable(c, art, err)
			c.String(http.StatusBadGateway, "upstream credential unavailable")
			return
		}
		slog.WarnContext(c.Request.Context(), "rpm metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(statusCode, contentType, body)
}
