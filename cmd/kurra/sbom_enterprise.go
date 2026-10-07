//go:build enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/enterprise/sbom"
	sbompg "github.com/kurra-dev/kurra/enterprise/sbom/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newSBOMExtension wires up automatic SBOM generation for docker/helm
// artifacts — see the OSS-tagged twin of this file and
// cache.SBOMTrigger's doc. Like newArtifactGovernanceChecker, always
// wired in here — the license/sbom_enabled gates live inside
// sbom.Trigger.Trigger itself.
//
// The generate worker and its error handler register on the shared job
// registry; enqueueing goes through reg.Enqueuer.
func newSBOMExtension(
	reg *jobqueue.Registry,
	database *bun.DB,
	gateway *cache.Gateway,
	ociImages ociimage.Store,
	registryStore registries.Store,
	entitlementChecker entitlement.Checker,
	tp trace.TracerProvider,
) (trigger cache.SBOMTrigger, extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := sbompg.New(database)

	jobqueue.Register(reg, &sbom.Worker{
		Store:      store,
		OCIImages:  ociImages,
		Registries: registryStore,
		Gateway:    gateway,
		Tracer:     tp.Tracer("kurra/sbom"),
	})

	reg.HandleErrors(sbom.GenerateArgs{}.Kind(), &sbom.ErrorHandler{Store: store})

	sbomTrigger := &sbom.Trigger{
		Enqueue:     reg.Enqueuer(),
		Store:       store,
		Entitlement: entitlementChecker,
		Settings:    gateway.Settings,
	}

	extend := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		sbom.RegisterRoutes(admin, store, gateway, reg.Enqueuer(), deps.PresignTTL)
	}

	return sbomTrigger, extend
}
