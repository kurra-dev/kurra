//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newOSVIngestExtension is nil in the OSS build — proactive background
// OSV sync is an enterprise-only capability (internal/osv's data model
// and Store stay OSS-core regardless — see its package doc). See the
// enterprise-tagged twin of this file and
// the OSV ingestion design.
func newOSVIngestExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), stop func(context.Context) error, err error) {
	return nil, nil, nil
}
