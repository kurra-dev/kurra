package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withAptAuth requires a token as the HTTP Basic password — the
// auth.conf(.d)/embedded user:pass@host convention a real apt client
// sends for a private repository (see
// https://manpages.debian.org/bookworm/apt/apt_auth.conf.5.en.html).
//
// Every 401 carries `WWW-Authenticate: Basic realm="kurra"`: apt sends the
// credentials of an auth.conf entry only after it has been challenged.
func withAptAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, basicPasswordToken, basicChallenge)
}

// aptHandler serves the apt repository named by the first path segment, the
// registry's slug; the rest is the repository-relative path a real client's
// sources.list entry (deb https://.../apt/{slug} {suite} {component})
// produces verbatim.
//
// A slug that names one of the tenant's apt registries is served from the
// registry: a hosted registry answers from the packages uploaded to it, a
// miss is a 404 that never reaches an upstream, and a removed registry is a
// 404 too. A mirror registry is served by serveAptMirror. A slug that names
// no registry is a 404.
//
// @Summary		apt repository protocol
// @Description	path is "{slug}/{rest}", where rest is an ordinary apt repository-relative
// @Description	path (dists/... or pool/...): see https://wiki.debian.org/DebianRepository/Format.
// @Description	A hosted registry answers dists/{suite}/Release, InRelease and Release.gpg (with
// @Description	tenant signing, the signed copies the tenant uploaded, byte for byte; nothing is
// @Description	served for a suite until its first signature is accepted),
// @Description	dists/{suite}/{component}/binary-{arch}/Packages[.gz|.xz] and the by-hash copies
// @Description	of those under by-hash/SHA256 and by-hash/SHA512 (the last few versions of a
// @Description	suite's index files stay available by hash), pool/ files and key.pgp. HEAD,
// @Description	conditional requests and Range are answered. Hosted registries are binary-only:
// @Description	there are no Sources indexes and no source files, so apt-get source finds
// @Description	nothing. A mirror live-proxies Release, InRelease, Release.gpg and every other
// @Description	file of dists/ that is not by-hash (and the index files of a flat repository,
// @Description	addressed with a leading "./"): credentialed, relayed byte for byte, never cached
// @Description	for good, served stale when the upstream is down, and answered with the
// @Description	upstream's Retry-After while it throttles. HEAD, If-None-Match and Range are
// @Description	answered for these from the fetched copy. Index files under by-hash/SHA256 and
// @Description	by-hash/SHA512 are cached under the registry's own prefix only after their bytes
// @Description	hash to the name in the path (SHA1 and MD5Sum directories are a 404), and package
// @Description	and source files under pool/ (or beside a flat repository's index) are cached the
// @Description	same way; both answer GET only (HEAD is a 405) and ignore Range.
// @Description	A package whose name a hosted registry of the organisation reserves, or the
// @Description	tenant has ever hosted, is a 403, also when it is cached. The name in the file
// @Description	name is checked first; when any name is denied the package's own control data is
// @Description	read too, and the package is refused when its Package field or anything it
// @Description	Provides is denied. The Release and index files are signed by the upstream and
// @Description	passed through untouched, so a client that lists a denied package still gets the
// @Description	403 when it downloads it, and apt aborts the install; pin the package to the
// @Description	registry that should supply it.
// @Tags			apt
// @Security		BasicAuth
// @Param			path	path	string	true	"{slug}/{apt repository-relative path}"
// @Success		200	{object}	object	"Release/Packages bytes, or the requested .deb"
// @Failure		400	{string}	string	"invalid apt path"
// @Failure		403	{string}	string	"package reserved by a hosted registry, or apt disabled for the tenant"
// @Failure		404	{string}	string	"unknown registry, unrecognized route, or no such file"
// @Failure		405	{string}	string	"HEAD on a mirror's package or by-hash file"
// @Failure		429	{string}	string	"the upstream is rate limiting kurra"
// @Failure		502	{string}	string	"upstream or storage unavailable, its credential could not be resolved, or bytes that failed the by-hash check"
// @Router			/apt/{path} [get]
// @Router			/apt/{path} [head]
func aptHandler(deps Deps) gin.HandlerFunc {
	var resolve gin.HandlerFunc
	if deps.RegistryResolver != nil {
		asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
		resolve = ResolveRegistry(deps.RegistryResolver, ecosystem.Apt, "slug", asText)
	}
	return func(c *gin.Context) {
		raw := strings.Trim(c.Param("path"), "/")
		if raw == "" || strings.Contains(raw, "..") {
			c.String(http.StatusBadRequest, "invalid apt path")
			return
		}
		slug, rest, _ := strings.Cut(raw, "/")
		if slug == "" {
			c.String(http.StatusBadRequest, "invalid apt path")
			return
		}

		if resolve != nil {
			_, err := deps.RegistryResolver.ResolvePath(c.Request.Context(), PrincipalFrom(c).TenantID, ecosystem.Apt, slug)
			switch {
			case err == nil:
				c.Params = append(c.Params, gin.Param{Key: "slug", Value: slug})
				resolve(c)
				if c.IsAborted() {
					return
				}
				serveAptRegistry(c, deps, RegistryFrom(c), rest)
				return
			case errors.Is(err, registries.ErrRemoved):
				c.String(http.StatusNotFound, "registry not found")
				return
			case !errors.Is(err, registries.ErrNotFound):
				WriteInternalError(c, err, "apt registry lookup")
				return
			}
		}
		if rest == "" {
			c.String(http.StatusBadRequest, "invalid apt path")
			return
		}
		c.String(http.StatusNotFound, "registry not found")
	}
}

// serveAptRegistry serves rest, the path after the slug, from the registry reg
// the request resolved to.
func serveAptRegistry(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	if reg.Kind == registries.KindHosted {
		if deps.AptHosted == nil || rest == "" || !deps.AptHosted.ServePath(c, reg, rest) {
			c.String(http.StatusNotFound, "unknown apt route")
		}
		return
	}
	if rest == "" {
		c.String(http.StatusBadRequest, "invalid apt path")
		return
	}
	serveAptMirror(c, deps, reg, rest)
}
