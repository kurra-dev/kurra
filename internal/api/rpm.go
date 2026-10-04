package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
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

// rpmIsRepomd reports whether a repository-relative path is repomd.xml, its
// detached GPG signature repomd.xml.asc or the public key repomd.xml.key: the
// small, mutable files a real dnf/yum client verifies everything else
// against, unlike the checksum-named, immutable files under repodata/.
func rpmIsRepomd(path string) bool {
	return path == "repodata/repomd.xml" || path == "repodata/repomd.xml.asc" || path == "repodata/repomd.xml.key"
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
// upstream: repomd.xml, its signature and key, and repodata/ files without a
// checksum in their name are live-proxied and served stale when the upstream
// is down; repodata/ files named by their sha256 and package files are
// cache-through. See docs/rpm/README.md.
//
// @Summary		yum/dnf repository protocol
// @Description	path is the repository-relative path after the registry slug. A hosted
// @Description	registry answers repodata/repomd.xml (with ETag), repodata/repomd.xml.asc and
// @Description	repodata/repomd.xml.key (with tenant signing), the checksum-named
// @Description	repodata/{sha256}-{primary,filelists,other}.xml.gz files and
// @Description	Packages/{name}-{version}-{release}.{arch}.rpm from what was uploaded to it;
// @Description	with tenant signing nothing is served until the first signature is accepted.
// @Description	A hosted registry answers HEAD, conditional requests (If-None-Match,
// @Description	If-Modified-Since) and Range for all of them: repomd.xml, its signature and the
// @Description	key carry an ETag (the sha256 of the bytes) and Last-Modified, a package's ETag
// @Description	is its content digest. A mirror's live-proxied metadata answers HEAD,
// @Description	If-None-Match and Range from the fetched copy; its packages and checksum-named
// @Description	files answer GET only (HEAD is a 405) and ignore Range, sending the whole file.
// @Description	No metalink or mirrorlist is served: use baseurl.
// @Description	A mirror live-proxies repodata/repomd.xml, .asc and .key and every repodata/
// @Description	file without a sha256 in its name (never cached for good, served stale when the
// @Description	upstream is down), and serves repodata/{sha256}-* files (verified against the
// @Description	name) and package files cache-through, stored under the registry's own prefix.
// @Description	A package that a hosted registry of the organisation reserves, or the tenant has
// @Description	ever hosted, is a 403, also when it is cached; the repository metadata is
// @Description	passed through untouched, so a client that lists the package still gets the 403
// @Description	when it downloads it. That covers the package's own name and any name it
// @Description	provides or obsoletes.
// @Tags			rpm
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"repository-relative path"
// @Success		200	{object}	object	"repomd.xml bytes, or the requested repodata/package file"
// @Failure		400	{string}	string	"invalid rpm path"
// @Failure		403	{string}	string	"package reserved by a hosted registry, or rpm disabled for the tenant"
// @Failure		404	{string}	string	"unknown registry, unrecognized route, or the upstream has no such file"
// @Failure		405	{string}	string	"HEAD on a mirror's package or checksum-named metadata file"
// @Failure		429	{string}	string	"the upstream is rate limiting kurra"
// @Failure		502	{string}	string	"upstream or storage unavailable, or its credential could not be resolved"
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
