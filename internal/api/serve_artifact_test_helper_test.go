package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// serveArtifact serves art through serveArtifactWithAdapter with the adapter
// the Gateway's registry has for art's ecosystem, as an artifact route.
func serveArtifact(c *gin.Context, deps Deps, art registry.Artifact) {
	adapter, ok := deps.Gateway.Registry.Adapter(art.Ecosystem)
	if !ok {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}
	serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact)
}
