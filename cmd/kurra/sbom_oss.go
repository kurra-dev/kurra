//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newSBOMExtension is nil in the OSS build — automatic SBOM generation is
// an enterprise-only capability. See the enterprise-tagged twin of this
// file and cache.SBOMTrigger's doc.
func newSBOMExtension(
	ctx context.Context,
	database *bun.DB,
	jobqueuePool *pgxpool.Pool,
	gateway *cache.Gateway,
	ociImages ociimage.Store,
	registryStore registries.Store,
	entitlementChecker entitlement.Checker,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (trigger cache.SBOMTrigger, stop func(context.Context) error, extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), err error) {
	return nil, nil, nil, nil
}
