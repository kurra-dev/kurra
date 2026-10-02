package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// bearerOrBasicToken accepts Bearer (GOAUTH) then Basic password (netrc,
// any username), UP-GO-03.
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

// goModHandler serves the GOPROXY protocol under one catch-all route —
// gin's *wildcard, like stdlib's {wildcard...}, can't be followed by a
// literal segment, so the @v/list, @latest, and @v/{version}.{info,mod,zip}
// suffixes are parsed here instead of in the route pattern. Wire as:
//
//	engine.GET("/go/*module", withGoAuth(deps.Tokens), goModHandler(deps))
//
// @latest and @v/list are mutable — new versions get published — so
// they're proxied live, uncached, like npm's package doc. A specific
// version's .info/.mod/.zip is immutable once published (the protocol
// guarantees this), so it goes through the cache.
//
// @Summary		Go module proxy (GOPROXY protocol)
// @Description	https://go.dev/ref/mod#goproxy-protocol. module captures the whole
// @Description	remaining path, one of: {module}/@latest, {module}/@v/list (both
// @Description	live-proxied, mutable), or {module}/@v/{version}.{info,mod,zip}
// @Description	(cache-through, immutable once published).
// @Tags			go
// @Security		BearerAuth
// @Param			module	path	string	true	"Module path + @latest, @v/list, or @v/{version}.{info,mod,zip}"
// @Success		200	{object}	object	"module .info JSON, a newline-separated version list, .mod text, or .zip bytes"
// @Failure		404	{string}	string	"malformed @v path"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/go/{module} [get]
func goModHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		modPath := strings.TrimPrefix(c.Param("module"), "/")

		if module, ok := strings.CutSuffix(modPath, "/@latest"); ok {
			if !goValidModule(module) {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if deps.GoModulePublish != nil && deps.GoModulePublish.ServeMeta(c, PrincipalFrom(c), module, "@latest") {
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
			if deps.GoModulePublish != nil && deps.GoModulePublish.ServeMeta(c, PrincipalFrom(c), module, "@v/list") {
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

		// Try a tenant's own uploaded module first (an enterprise-only
		// capability — see GoModulePublishExtension), falling through
		// to the mirror only if nothing's been uploaded by this exact
		// (module, version). module is already escaped by the go tool
		// (uppercase as "!"+lowercase), same key space a tenant's own
		// upload was stored under (see enterprise/gomodpublish).
		if deps.GoModulePublish != nil && deps.GoModulePublish.ServeContent(c, PrincipalFrom(c), module, version, ext) {
			return
		}

		// module is already escaped by the go tool (uppercase as
		// "!"+lowercase) — passed through as-is to upstream and as the
		// cache key, never re-escaped.
		// 404/410 are the only statuses GOPROXY=a,b falls through on
		// (UP-GO-01).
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
