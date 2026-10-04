//go:build enterprise

package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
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
// Builds its own dedicated River client (jobqueue.New) rather than
// sharing kurra's riverui-only one built in main.go: the two serve
// different purposes (this one actually runs the worker via Start; the
// riverui one is query-only) and River's job queue is fully DB-mediated,
// so more than one client instance against the same database is a normal
// pattern — the same reasoning riverui's own separate client already
// relies on.
//
// stop must be called during shutdown (nil-safe callers should still
// check err first) to let any in-flight sbom.generate job finish before
// the process exits.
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
	store := sbompg.New(database)

	workers := river.NewWorkers()
	river.AddWorker(workers, &sbom.Worker{
		Store:      store,
		OCIImages:  ociImages,
		Registries: registryStore,
		Gateway:    gateway,
		Tracer:     tp.Tracer("kurra/sbom"),
	})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, &sbom.ErrorHandler{Store: store})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build sbom job queue client: %w", err)
	}
	if err := client.Start(ctx); err != nil {
		return nil, nil, nil, fmt.Errorf("start sbom job queue client: %w", err)
	}

	sbomTrigger := &sbom.Trigger{
		Enqueue:     client,
		Store:       store,
		Entitlement: entitlementChecker,
		Settings:    gateway.Settings,
	}

	extend := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		sbom.RegisterRoutes(admin, store, gateway, client, deps.PresignTTL)
	}

	return sbomTrigger, client.Stop, extend, nil
}
