package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/registries"
)

// helmAuthToken accepts a bearer token, then HTTP Basic with the token as the
// password: what `helm repo add <name> <url> --username x --password <token>`
// sends. Helm sends the credentials without waiting for a challenge.
func helmAuthToken(r *http.Request) (string, bool) {
	if token, ok := bearerToken(r); ok {
		return token, true
	}
	return basicPasswordToken(r)
}

// registerHelmRoutes mounts the classic Helm chart repository under
// /helm/<slug>/: every request is authenticated, then resolved to one of the
// tenant's Helm registries (404 for an unknown or removed slug), then served
// by the registry's kind. Reads need the helm:read permission; the writes
// (ChartMuseum-style upload and delete) check helm:push in their handler, so a
// refused attempt is audited. Errors are plain text, which Helm prints.
// Nothing is registered without Deps.RegistryResolver.
func registerHelmRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/helm/:slug",
		withTokenChallenge(deps.Tokens, deps.PermissionResolver, helmAuthToken, basicChallenge),
		ResolveRegistry(deps.RegistryResolver, registries.Helm, "slug", asText, WithHandlerWritePermissions()),
		TenantRateLimit(deps))

	read := func(path string, h gin.HandlerFunc) {
		g.GET(path, h)
		g.HEAD(path, h)
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			g.Handle(method, path, helmMethodNotAllowed("GET, HEAD"))
		}
	}
	read("/index.yaml", func(c *gin.Context) {
		if h, ok := helmHostedFor(c, deps); ok {
			h.ServeIndex(c, RegistryFrom(c))
		}
	})
	read("/charts/:name/:versionfile", func(c *gin.Context) {
		h, ok := helmHostedFor(c, deps)
		if !ok {
			return
		}
		file := c.Param("versionfile")
		if version, found := strings.CutSuffix(file, ".tgz.prov"); found && version != "" {
			h.ServeChart(c, RegistryFrom(c), c.Param("name"), version, true)
			return
		}
		if version, found := strings.CutSuffix(file, ".tgz"); found && version != "" {
			h.ServeChart(c, RegistryFrom(c), c.Param("name"), version, false)
			return
		}
		c.String(http.StatusNotFound, "not found")
	})

	g.POST("/api/charts", func(c *gin.Context) {
		if h, ok := helmHostedFor(c, deps); ok {
			h.HandleUpload(c)
		}
	})
	g.DELETE("/api/charts/:name/:version", func(c *gin.Context) {
		if h, ok := helmHostedFor(c, deps); ok {
			h.HandleDelete(c, c.Param("name"), c.Param("version"))
		}
	})
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		g.Handle(method, "/api/charts", helmMethodNotAllowed("POST"))
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch} {
		g.Handle(method, "/api/charts/:name/:version", helmMethodNotAllowed("DELETE"))
	}
}

func helmMethodNotAllowed(allow string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Allow", allow)
		c.String(http.StatusMethodNotAllowed, "method not allowed: this route takes "+allow)
	}
}

// helmHostedFor returns the hosted handler of the resolved registry, writing
// a 404 when the registry is not a hosted one this build can serve: a classic
// chart repository is a hosted registry's view, and a mirror has none.
func helmHostedFor(c *gin.Context, deps Deps) (HelmHosted, bool) {
	if RegistryFrom(c).Kind != registries.KindHosted || deps.HelmHosted == nil {
		c.String(http.StatusNotFound, "not found")
		return nil, false
	}
	return deps.HelmHosted, true
}
