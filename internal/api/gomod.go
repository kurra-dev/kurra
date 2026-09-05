package api

import (
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// gomodUpstream is a var, not a const, so tests can point it at a stub
// server — see gomod_test.go.
var gomodUpstream = "https://proxy.golang.org"

// withGoAuth requires a bearer token, matching npm/NuGet's convention.
// Verified against the real `go` CLI (see tests/gomod/README.md): the go
// command flatly refuses to attach any credentials — bearer, Basic, or
// netrc/GOAUTH — to a plain-http GOPROXY (cmd/go/internal/web/http.go
// rejects a URL-embedded user:pass outright, and cmd/go/internal/auth.
// AddCredentials panics if the scheme isn't https). Bearer only actually
// reaches `go` once kurra sits behind TLS.
func withGoAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerToken)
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

		if strings.HasSuffix(modPath, "/@latest") || strings.HasSuffix(modPath, "/@v/list") {
			proxyGoModuleMeta(c, modPath)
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

		// module is already escaped by the go tool (uppercase as
		// "!"+lowercase) — passed through as-is to upstream and as the
		// cache key, never re-escaped.
		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "go",
			Name:      module,
			Version:   version,
			Path:      ext,
		})
	}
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

// proxyGoModuleMeta live-proxies @latest (a single version's .info JSON)
// and @v/list (a newline-separated version list) — neither contains
// upstream URLs, so unlike npm/NuGet/cargo there's nothing to rewrite.
func proxyGoModuleMeta(c *gin.Context, path string) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, gomodUpstream+"/"+path, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	c.AbortWithStatus(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}
