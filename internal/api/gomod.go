package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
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
func withGoAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerOrBasicToken)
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
		ResolveRegistry(deps.RegistryResolver, registries.Go, "slug", asText),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a slug is
	// answered by the slug lookup.
	g.GET("", goModHandler(deps))
	g.GET("/*module", goModHandler(deps))
}

// goModHandler serves the GOPROXY protocol of the resolved registry under one
// catch-all route — gin's *wildcard, like stdlib's {wildcard...}, can't be
// followed by a literal segment, so the @v/list, @latest, and
// @v/{version}.{info,mod,zip} suffixes are parsed here instead of in the
// route pattern.
//
// A hosted registry answers from the modules uploaded to it; a miss is a 404
// and never reaches an upstream. A mirror proxies its upstream: @latest and
// @v/list are mutable — new versions get published — so they're proxied live,
// uncached, like npm's package doc, and a specific version's .info/.mod/.zip
// is immutable once published (the protocol guarantees this), so it goes
// through the cache.
//
// @Summary		Go module proxy (GOPROXY protocol)
// @Description	https://go.dev/ref/mod#goproxy-protocol. module captures the whole
// @Description	remaining path, one of: {module}/@latest, {module}/@v/list, or
// @Description	{module}/@v/{version}.{info,mod,zip}. A hosted registry answers from its
// @Description	uploaded modules, and a module or version it does not have is a 404 that
// @Description	never reaches an upstream. A mirror live-proxies @latest and @v/list and
// @Description	serves a version's files cache-through. Accepts Bearer (GOAUTH) and Basic
// @Description	(netrc, any user name) credentials.
// @Tags			go
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			module	path	string	true	"Module path + @latest, @v/list, or @v/{version}.{info,mod,zip}"
// @Success		200	{object}	object	"module .info JSON, a newline-separated version list, .mod text, or .zip bytes"
// @Failure		404	{string}	string	"unknown registry, module or version, or a malformed @v path"
// @Failure		502	{string}	string	"upstream or storage unavailable"
// @Router			/go/{slug}/{module} [get]
func goModHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		modPath := strings.TrimPrefix(c.Param("module"), "/")
		reg := RegistryFrom(c)
		hosted := reg.Kind == registries.KindHosted
		if hosted && deps.GoModuleHosted == nil {
			c.String(http.StatusNotFound, "not found")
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
			proxyGoModuleMeta(c, deps, module, "@latest")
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
			proxyGoModuleMeta(c, deps, module, "@v/list")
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

		// module and version are already escaped by the go tool (uppercase as
		// "!"+lowercase), the same key space an upload is stored under.
		if hosted {
			deps.GoModuleHosted.ServeContent(c, reg, module, version, ext)
			return
		}

		// module is already escaped by the go tool (uppercase as
		// "!"+lowercase) — passed through as-is to upstream and as the
		// cache key, never re-escaped.
		// 404/410 are the only statuses GOPROXY=a,b falls through on.
		serveArtifactRelaying(c, deps, registry.Artifact{
			Ecosystem: "go",
			Name:      module,
			Version:   version,
			Path:      ext,
		}, http.StatusNotFound, http.StatusGone)
	}
}

// goValidModule reports whether escaped is a GOPROXY-escaped module path
// (https://go.dev/ref/mod#goproxy-protocol) that unescapes to a valid
// import path. CheckImportPath rather than CheckPath: the go command also
// probes path prefixes such as golang.org/x.
func goValidModule(escaped string) bool {
	elems := strings.Split(escaped, "/")
	for i, e := range elems {
		// UnescapeVersion unescapes one element ("!x" to "X") and rejects
		// uppercase, non-ASCII, empty and dot-only elements.
		u, err := module.UnescapeVersion(e)
		if err != nil {
			return false
		}
		elems[i] = u
	}
	return module.CheckImportPath(strings.Join(elems, "/")) == nil
}

// goValidVersion reports whether escaped is a GOPROXY-escaped version.
// .mod and .zip must name a canonical version; .info also accepts
// queries such as branch names.
func goValidVersion(escaped, ext string) bool {
	v, err := module.UnescapeVersion(escaped)
	if err != nil {
		return false
	}
	return ext == "info" || module.CanonicalVersion(v) == v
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

// proxyGoModuleMeta live-proxies module's @latest (a single version's .info
// JSON) or @v/list (a newline-separated version list) — whichever metaPath
// ("@latest" or "@v/list") goModHandler already matched — through
// cache.Gateway.FetchMetadataLive: credentialed, rate-limited against the
// same per-upstream budget as a .zip download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path (see
// the gateway standardisation plan). Neither document contains
// upstream URLs, so unlike npm/NuGet/cargo there's nothing to rewrite.
func proxyGoModuleMeta(c *gin.Context, deps Deps, module, metaPath string) {
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "go", Name: module, Path: metaPath}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	adapter, ok := deps.Registry.Adapter("go")
	if !ok {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "go module metadata fetch failed", "module", module, "path", metaPath, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(statusCode, contentType, body)
}
