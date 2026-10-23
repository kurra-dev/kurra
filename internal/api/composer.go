package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withComposerAuth requires a token as the HTTP Basic password, Composer's own
// auth.json "http-basic": {host: {username, password}} convention
// (https://getcomposer.org/doc/articles/http-basic-authentication.md), or as a
// bearer token, its "bearer": {host: token} convention
// (https://getcomposer.org/doc/articles/authentication-for-private-packages.md#bearer).
// Applies uniformly across this whole ecosystem's routes, dist downloads
// included: a Composer client's auth.json is matched by host, not by path, and
// dist.url is on this same host, so the client sends the same credentials for it
// automatically.
//
// Every 401 carries `WWW-Authenticate: Basic realm="kurra"` (RFC 9110 section
// 11.6.1): Composer reads a 401 as a request for credentials, and without a
// challenge it cannot tell a missing login from a refused one.
func withComposerAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, bearerOrBasicToken, basicChallenge)
}

// registerComposerRoutes mounts the Composer repository protocol under
// /composer/<slug>/: every request is authenticated with the HTTP Basic
// password, then resolved to one of the tenant's Composer registries (404 for
// an unknown or removed slug), then served by that registry's kind. Errors are
// plain text. Nothing is registered without Deps.RegistryResolver.
//
// The POST route is Composer's security-advisory API, which only reads, so
// it needs the read permission like a GET. Any other write method is refused
// with a 405 that points at the upload endpoint, and a refused attempt on a
// hosted registry is audited.
func registerComposerRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/composer/:slug",
		withComposerAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.Composer, "slug", asText, AsReadRequest()),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a path is
	// answered by the slug lookup instead of a trailing-slash redirect.
	h := composerHandler(deps)
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		g.Handle(method, "", h)
		g.Handle(method, "/*path", h)
	}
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
// @Description	uploaded packages: packages.json names every package it holds in
// @Description	available-packages and points at its package list (packages/list.json,
// @Description	optional ?filter= with * wildcards); p2 documents carry version_normalized,
// @Description	time, and a dist with the zip's reference and sha1 under files/{vendor}/{package}/{version}/{reference}.zip.
// @Description	A package whose versions were all removed keeps an empty version list, and
// @Description	a package or version it never had is a 404 that never reaches an upstream.
// @Description	Every hosted document has a strong ETag and Last-Modified and Cache-Control
// @Description	private, no-cache; If-None-Match and If-Modified-Since answer 304, HEAD is
// @Description	answered, and a zip also answers Range. A write method is a 405 with Allow,
// @Description	audited on a hosted registry; packages are uploaded through the admin API.
// @Description	Credentials: HTTP Basic password or Bearer token; a 401 carries
// @Description	WWW-Authenticate: Basic realm="kurra". A mirror live-proxies packages.json and the p2 documents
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
// @Failure		405	{string}	string	"a write method, or HEAD on a mirror"
// @Failure		502	{string}	string	"upstream, credential or storage unavailable"
// @Failure		503	{string}	string	"upstream is rate limiting kurra; see Retry-After"
// @Router			/composer/{slug}/{path} [get]
// @Router			/composer/{slug}/{path} [head]
func composerHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.Trim(c.Param("path"), "/")
		if strings.Contains(rest, "..") {
			c.String(http.StatusBadRequest, "invalid composer path")
			return
		}
		reg := RegistryFrom(c)
		isHosted := reg.Kind == registries.KindHosted
		switch {
		case c.Request.Method == http.MethodGet:
		case c.Request.Method == http.MethodHead && isHosted:
		case c.Request.Method == http.MethodPost && !isHosted && rest == composerAdvisoryPath:
		default:
			composerUnsupported(c, deps, reg)
			return
		}

		if isHosted {
			if deps.ComposerHosted == nil || !deps.ComposerHosted.ServePath(c, reg, rest) {
				c.String(http.StatusNotFound, "unknown composer route")
			}
			return
		}
		serveComposerMirror(c, deps, reg, rest)
	}
}

// composerUnsupported answers a method the repository protocol does not have
// on the route: 405 with Allow, changing nothing. A mirror streams from its
// upstream and has no validators of its own to answer a HEAD with.
func composerUnsupported(c *gin.Context, deps Deps, reg registries.Registry) {
	if reg.Kind == registries.KindHosted && deps.ComposerHosted != nil {
		deps.ComposerHosted.ServeUnsupported(c, reg)
		return
	}
	c.Header("Allow", "GET")
	c.String(http.StatusMethodNotAllowed, "the Composer repository protocol is read-only; a mirror serves GET requests only")
}
