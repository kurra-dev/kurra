//go:build !saas

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
)

// newTelemetryIngestExtension is a no-op outside the saas build — the
// collector endpoint only ever runs on kurra-dev's own
// telemetry.kurra.dev instance, never a customer's compiled binary
// (even an enterprise one). See the saas-tagged twin of this file.
func newTelemetryIngestExtension(database *bun.DB) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
	return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {}
}
