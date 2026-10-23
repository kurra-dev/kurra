package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withApkAuth requires a token as the HTTP Basic password — the
// https://user:token@host/... repository URL a real apk client sends with
// every request to a private repository.
//
// Every 401 carries `WWW-Authenticate: Basic realm="kurra"`.
func withApkAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, basicPasswordToken, basicChallenge)
}

// registerApkRoutes mounts the Alpine repository layout under /apk/<slug>/:
// every request is authenticated with the HTTP Basic password, then resolved
// to one of the tenant's apk registries (404 for an unknown or removed slug),
// then served by that registry's kind. Errors are plain text. Nothing is
// registered without Deps.RegistryResolver.
func registerApkRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/apk/:slug",
		withApkAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.Apk, "slug", asText),
		TenantRateLimit(deps))
	h := apkHandler(deps)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		g.Handle(method, "", h)
		g.Handle(method, "/*path", h)
	}
}

// apkHandler serves the Alpine repository of the resolved registry: the path
// after the slug is {branch}/{repository}/{architecture}/{file}, what a real
// client's repositories entry produces verbatim. A hosted registry answers
// from what was uploaded to it, a miss being a 404 that never reaches an
// upstream. A mirror proxies its upstream: APKINDEX.tar.gz is live-proxied,
// credentialed, relayed byte for byte (it carries the signature a client
// verifies it with), served stale when the upstream is down and answered with
// the upstream's Retry-After while it throttles; .apk files are cached under
// the registry's own prefix and answer GET only (HEAD is a 405). A package
// whose name a hosted registry of the organisation reserves, or the tenant has
// ever hosted, is a 403, also when it is cached. A mirror's branches,
// repositories and architectures settings limit what it serves; anything
// outside them is a 404 without an upstream request.
//
// @Summary		Alpine apk repository protocol
// @Tags			apk
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"{branch}/{repository}/{architecture}/{APKINDEX.tar.gz or name-version-rN.apk}"
// @Success		200	{object}	object	"APKINDEX.tar.gz bytes, or the requested .apk"
// @Failure		403	{string}	string	"package reserved by a hosted registry, or apk disabled for the tenant"
// @Failure		404	{string}	string	"unknown registry, unrecognized route, or the upstream has no such file"
// @Failure		405	{string}	string	"HEAD on a mirror's package file"
// @Failure		429	{string}	string	"the upstream is rate limiting kurra"
// @Failure		502	{string}	string	"upstream or storage unavailable, or its credential could not be resolved"
// @Router			/apk/{slug}/{path} [get]
// @Router			/apk/{slug}/{path} [head]
func apkHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.Trim(c.Param("path"), "/")
		if rest == "" || strings.Contains(rest, "..") {
			c.String(http.StatusNotFound, "unknown apk route")
			return
		}
		reg := RegistryFrom(c)

		if reg.Kind == registries.KindHosted {
			if deps.ApkHosted == nil || !deps.ApkHosted.ServePath(c, reg, rest) {
				c.String(http.StatusNotFound, "unknown apk route")
			}
			return
		}
		serveApkMirror(c, deps, reg, rest)
	}
}
