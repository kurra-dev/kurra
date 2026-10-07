//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newSBOMExtension is nil in the OSS build — automatic SBOM generation is
// an enterprise-only capability. See the enterprise-tagged twin of this
// file and cache.SBOMTrigger's doc.
func newSBOMExtension(
	reg *jobqueue.Registry,
	database *bun.DB,
	gateway *cache.Gateway,
	ociImages ociimage.Store,
	registryStore registries.Store,
	entitlementChecker entitlement.Checker,
	tp trace.TracerProvider,
) (trigger cache.SBOMTrigger, extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	return nil, nil
}
