package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withComposerAuth requires a token as the HTTP Basic password —
// Composer's own auth.json "http-basic": {host: {username, password}}
// convention
// (https://getcomposer.org/doc/articles/http-basic-authentication.md).
// Composer has no native bearer convention. Applies uniformly across
// this whole ecosystem's routes, dist downloads included: a Composer
// client's auth.json is matched by host, not by path, and dist.url is
// rewritten to this same host, so the client sends the same Basic
// credentials for it automatically.
func withComposerAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// registerComposerRoutes mounts the Composer repository protocol under
// /composer/<slug>/: every request is authenticated with the HTTP Basic
// password, then resolved to one of the tenant's Composer registries (404 for
// an unknown or removed slug), then served by that registry's kind. Errors are
// plain text. Nothing is registered without Deps.RegistryResolver.
//
// The POST route is Composer's security-advisory API, which only reads, so
// it needs the read permission like a GET.
func registerComposerRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/composer/:slug",
		withComposerAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.Composer, "slug", asText, AsReadRequest()),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a path is
	// answered by the slug lookup instead of a trailing-slash redirect.
	g.GET("", composerHandler(deps))
	g.GET("/*path", composerHandler(deps))
	g.POST("/*path", composerHandler(deps))
}

// composerHandler serves the Composer repository protocol of the resolved
// registry. A hosted registry answers from the packages uploaded to it: a miss
// is a 404 and never reaches an upstream, and its stored zips are served under
// files/.... A mirror proxies its upstream: packages.json, the
// p2/{vendor}/{package}[~dev].json provider documents (Packagist's "provider
// v2" protocol, the only one implemented; v1's providers-url and
// provider-includes are stripped from packages.json), the security-advisory
// API, and dist downloads under dists/ and dist/. See docs/composer/README.md.
//
// @Summary		Composer repository protocol
// @Description	path is the part after the registry slug: packages.json and
// @Description	p2/{vendor}/{package}[~dev].json. A hosted registry answers from its
// @Description	uploaded packages (p2 documents with version_normalized and dist URLs
// @Description	under its own prefix, zips under files/{vendor}/{package}/{version}.zip),
// @Description	and a package or version it does not have is a 404 that never reaches
// @Description	an upstream. A mirror live-proxies packages.json and the p2 documents
// @Description	through its own upstream and credential (the last good copy is served
// @Description	when the upstream is down) with every dist.url rewritten to its own
// @Description	dists/{vendor}/{package}/{reference}.{type} download, or to
// @Description	dist/{vendor}/{package}/{token} when the upstream gives no usable
// @Description	reference. A dist download is cache-through under the registry's own
// @Description	storage prefix. A package name that a hosted registry of the organisation
// @Description	reserves, or that the tenant has ever hosted, is a 403 on every mirror
// @Description	route; the reason does not say which registry holds it. A rate-limited
// @Description	dist download is a 503 with Retry-After.
// @Tags			composer
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"packages.json, a p2 document, a files path, or a dist download"
// @Success		200	{object}	object	"packages.json/p2 JSON, or the requested archive"
// @Failure		400	{string}	string	"invalid composer path"
// @Failure		403	{string}	string	"package reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry, package, version or route"
// @Failure		502	{string}	string	"upstream, credential or storage unavailable"
// @Failure		503	{string}	string	"upstream is rate limiting kurra; see Retry-After"
// @Router			/composer/{slug}/{path} [get]
func composerHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.Trim(c.Param("path"), "/")
		if strings.Contains(rest, "..") {
			c.String(http.StatusBadRequest, "invalid composer path")
			return
		}
		if c.Request.Method != http.MethodGet && rest != composerAdvisoryPath {
			c.String(http.StatusNotFound, "unknown composer route")
			return
		}

		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted {
			if c.Request.Method != http.MethodGet || deps.ComposerHosted == nil || !deps.ComposerHosted.ServePath(c, reg, rest) {
				c.String(http.StatusNotFound, "unknown composer route")
			}
			return
		}
		serveComposerMirror(c, deps, reg, rest)
	}
}
