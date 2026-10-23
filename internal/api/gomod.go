package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// bearerOrBasicToken accepts Bearer (GOAUTH) then Basic password (netrc,
// any username).
func bearerOrBasicToken(r *http.Request) (string, bool) {
	if token, ok := bearerToken(r); ok {
		return token, true
	}
	return basicPasswordToken(r)
}

// withGoAuth requires a bearer or Basic-password token. Verified against the real `go` CLI (see tests/gomod/README.md): the go
// command flatly refuses to attach any credentials — bearer, Basic, or
// netrc/GOAUTH — to a plain-http GOPROXY (cmd/go/internal/web/http.go
// rejects a URL-embedded user:pass outright, and cmd/go/internal/auth.
// AddCredentials panics if the scheme isn't https). Bearer only actually
// reaches `go` once kurra sits behind TLS.
//
// Every 401 carries `WWW-Authenticate: Basic realm="kurra"` (RFC 9110 section
// 11.6.1): the go command sends netrc credentials after such a challenge, and
// a GOAUTH command receives the challenge's headers to decide what to supply.
func withGoAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, bearerOrBasicToken, basicChallenge)
}

// registerGoRoutes mounts the GOPROXY protocol under /go/<slug>/: every
// request is authenticated, then resolved to one of the tenant's Go registries
// (404 for an unknown or removed slug), then served by that registry's kind.
// Errors are plain text, which the go command prints. Nothing is registered
// without Deps.RegistryResolver.
func registerGoRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/go/:slug",
		withGoAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.Go, "slug", asText),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a slug is
	// answered by the slug lookup.
	h := goModHandler(deps)
	g.GET("", h)
	g.GET("/*module", h)
	g.HEAD("", h)
	g.HEAD("/*module", h)
	// GOPROXY is read-only: any write is refused clearly instead of falling
	// into the router's bare 404.
	unsupported := goUnsupported(deps)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		g.Handle(method, "", unsupported)
		g.Handle(method, "/*module", unsupported)
	}
}

// goUnsupported answers a write method with 405: the protocol has no write
// operations, and nothing changes.
func goUnsupported(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted && deps.GoModuleHosted != nil {
			deps.GoModuleHosted.ServeUnsupported(c, reg)
			return
		}
		c.Header("Allow", "GET")
		c.String(http.StatusMethodNotAllowed, "the Go module proxy protocol is read-only")
	}
}

// goModHandler serves the GOPROXY protocol of the resolved registry under one
// catch-all route — gin's *wildcard, like stdlib's {wildcard...}, can't be
// followed by a literal segment, so the @v/list, @latest, and
// @v/{version}.{info,mod,zip} suffixes are parsed here instead of in the
// route pattern.
//
// A hosted registry answers from the modules uploaded to it; a miss is a 404
// and never reaches an upstream. A mirror proxies its own upstream:
// @latest and @v/list are mutable — new versions get published — so they're
// proxied live (and served stale when the upstream is down), and a specific
// version's .info/.mod/.zip is immutable once published (the protocol
// guarantees this), so it goes through the cache. A mirror also proxies the
// public checksum database under sumdb/<name>/ for clients that cannot reach
// it; a hosted registry answers 404 there.
//
// @Summary		Go module proxy (GOPROXY protocol)
// @Description	https://go.dev/ref/mod#goproxy-protocol. module captures the whole
// @Description	remaining path, one of: {module}/@latest, {module}/@v/list,
// @Description	{module}/@v/{version}.{info,mod,zip} or sumdb/{name}/{request}. A hosted
// @Description	registry answers from its uploaded modules, and a module or version it does
// @Description	not have is a 404 that never reaches an upstream. A mirror live-proxies
// @Description	@latest and @v/list (served stale when the upstream is down) and serves a
// @Description	version's files cache-through, from its own upstream with its own upstream
// @Description	credential. An upstream 404 or 410 is relayed as that status so a GOPROXY
// @Description	list moves on to its next entry. A hosted registry also answers HEAD, conditional
// @Description	(If-None-Match, If-Modified-Since) and Range requests, with a strong ETag on
// @Description	every document and Cache-Control private, no-cache. A module path reserved by a hosted registry
// @Description	of the organisation, or ever published to one by the tenant, is a 403 on a
// @Description	mirror (not a 404, which would let a GOPROXY list fall through to the next
// @Description	entry), also when a copy is cached; golang.org/toolchain is never denied. A
// @Description	mirror proxies the .info of a version query (a branch, a commit id) live and
// @Description	never stores it. A mirror proxies the checksum databases sum.golang.org and
// @Description	sum.golang.google.cn under sumdb/{name}/ (supported, latest, lookup and
// @Description	tile requests) without sending any credential. Accepts Bearer (GOAUTH) and
// @Description	Basic (netrc, any user name) credentials.
// @Tags			go
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			module	path	string	true	"Module path + @latest, @v/list, or @v/{version}.{info,mod,zip}; or sumdb/{name}/{request}"
// @Success		200	{object}	object	"module .info JSON, a newline-separated version list, .mod text, .zip bytes, or a checksum database response"
// @Failure		307	"a module .zip GET on a registry whose delivery mode is redirect: Location is a short-lived presigned storage URL (Cache-Control no-store)"
// @Failure		403	{string}	string	"module path reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry, module or version, or a malformed @v path"
// @Failure		502	{string}	string	"upstream or storage unavailable, or the upstream credential could not be resolved"
// @Router			/go/{slug}/{module} [get]
// @Router			/go/{slug}/{module} [head]
func goModHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		modPath := strings.TrimPrefix(c.Param("module"), "/")
		reg := RegistryFrom(c)
		hosted := reg.Kind == registries.KindHosted
		if hosted && deps.GoModuleHosted == nil {
			c.String(http.StatusNotFound, "not found")
			return
		}
		// A mirror streams from its upstream and has no validators of its
		// own to answer a HEAD with.
		if !hosted && c.Request.Method == http.MethodHead {
			c.Header("Allow", "GET")
			c.String(http.StatusMethodNotAllowed, "HEAD is not supported on a mirror")
			return
		}
		if rest, ok := strings.CutPrefix(modPath, "sumdb/"); ok {
			// Hosted modules are not in the public checksum database; a
			// hosted registry says it has none, so the client asks the
			// next proxy or the database itself.
			if hosted {
				c.String(http.StatusNotFound, "not found")
				return
			}
			serveGoSumDB(c, deps, reg, rest)
			return
		}

		if module, ok := strings.CutSuffix(modPath, "/@latest"); ok {
			if !goValidModule(module) {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if hosted {
				deps.GoModuleHosted.ServeMeta(c, reg, module, "@latest")
				return
			}
			serveGoMirrorMeta(c, deps, reg, module, "@latest")
			return
		}
		if module, ok := strings.CutSuffix(modPath, "/@v/list"); ok {
			if !goValidModule(module) {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if hosted {
				deps.GoModuleHosted.ServeMeta(c, reg, module, "@v/list")
				return
			}
			serveGoMirrorMeta(c, deps, reg, module, "@v/list")
			return
		}

		module, file, ok := strings.Cut(modPath, "/@v/")
		if !ok {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		version, ext, ok := splitGoModFile(file)
		if !ok {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		// module legitimately contains "/" (a real module path), so only
		// ".." is rejected, not "/" itself — both module and version flow
		// into registry.Artifact.{Name,Version} below and from there into
		// a storage key (CacheKey never strips "..").
		if strings.Contains(module, "..") || strings.Contains(version, "..") {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		if !goValidModule(module) || !goValidVersion(version, ext) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		// module and version are escaped by the go tool (uppercase as
		// "!"+lowercase), the same key space an upload is stored under.
		if hosted {
			deps.GoModuleHosted.ServeContent(c, reg, module, version, ext)
			return
		}

		// The answer to a version query moves, so unlike a release's .info
		// it is proxied live and never stored.
		if ext == "info" {
			if q, ok := goVersionQuery(version); ok {
				serveGoMirrorMeta(c, deps, reg, module, "@v/"+q+".info")
				return
			}
		}

		serveGoMirrorContent(c, deps, reg, module, version, ext)
	}
}

// goValidModule reports whether escaped is a GOPROXY-escaped module path
// (https://go.dev/ref/mod#goproxy-protocol) that unescapes to a valid
// import path. CheckImportPath rather than CheckPath: the go command also
// probes path prefixes such as golang.org/x.
func goValidModule(escaped string) bool {
	_, ok := goUnescapeModule(escaped)
	return ok
}

// goUnescapeModule returns the module path an escaped one stands for, with
// ok false when it is not a valid import path.
func goUnescapeModule(escaped string) (string, bool) {
	elems := strings.Split(escaped, "/")
	for i, e := range elems {
		// UnescapeVersion unescapes one element ("!x" to "X") and rejects
		// uppercase, non-ASCII, empty and dot-only elements.
		u, err := module.UnescapeVersion(e)
		if err != nil {
			return "", false
		}
		elems[i] = u
	}
	path := strings.Join(elems, "/")
	return path, module.CheckImportPath(path) == nil
}

// goValidVersion reports whether escaped is a GOPROXY-escaped version.
// .mod and .zip must name a canonical version; .info also accepts
// queries such as branch names. A "/" is never part of a version: it would
// let one module's cache key be read as another module's.
func goValidVersion(escaped, ext string) bool {
	if strings.Contains(escaped, "/") || len(escaped) > goMaxVersionLen {
		return false
	}
	v, err := module.UnescapeVersion(escaped)
	if err != nil {
		return false
	}
	return ext == "info" || module.CanonicalVersion(v) == v
}

// goMaxVersionLen bounds an escaped version or version query.
const goMaxVersionLen = 256

// goVersionQuery reports whether escapedVersion names a version query (a
// branch, a commit, a prefix or another non-canonical version) rather than a
// release, and returns it unescaped.
func goVersionQuery(escapedVersion string) (string, bool) {
	v, err := module.UnescapeVersion(escapedVersion)
	if err != nil || module.CanonicalVersion(v) == v {
		return "", false
	}
	return v, true
}

// splitGoModFile splits a "@v/"-relative filename like "v1.2.3.zip" into
// its version and one of the three content extensions.
func splitGoModFile(file string) (version, ext string, ok bool) {
	for _, e := range [...]string{"info", "mod", "zip"} {
		if v, cut := strings.CutSuffix(file, "."+e); cut {
			return v, e, true
		}
	}
	return "", "", false
}
