package api

import (
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// serveArtifact serves art through serveArtifactWithAdapter with adapter, as an
// artifact route.
func serveArtifact(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter) {
	serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact)
}
