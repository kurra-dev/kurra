//go:build enterprise

package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/enterprise/osvingest"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// deltaSyncCoordinatorInterval is how often
// osvingest.DeltaSyncCoordinatorWorker fans out delta-sync jobs for every
// currently-enabled ecosystem — see
// the OSV ingestion design §2/§3. Fixed, not a Config field:
// unlike KURRA_ADVISORY_SWEEP_INTERVAL (which trades off freshness
// against re-checking a whole npm catalog nobody's actively auditing),
// this only ever fans out to ecosystems an org has explicitly opted into
// (see osvingest.RegisterRoutes) — an hourly cadence matching OSV's own
// data's real-world update frequency needs no per-deployment tuning.
const deltaSyncCoordinatorInterval = time.Hour

// newOSVIngestExtension wires up the proactive OSV background sync
// engine — see enterprise/osvingest's package doc. store is
// main.go's own osv/postgres.Store instance (OSS-core, built
// unconditionally alongside advisoryStore) — never a second Store, same
// "one shared instance" posture newAdvisorySweepExtension's doc
// describes for advisoryResolver.
//
// Builds its own dedicated River client (jobqueue.New) over the same
// jobqueuePool main.go already opened, rather than sharing the
// riverui-only client built later in main.go — same reasoning as
// newSBOMExtension's/newAdvisorySweepExtension's doc comments. Passes
// osvingest.Queues as jobqueue.New's extraQueues so this package's jobs
// never contend with river.QueueDefault's worker pool.
//
// stop must be called during shutdown to let an in-flight ingest batch
// finish before the process exits — same shape and caller contract as
// newSBOMExtension's/newAdvisorySweepExtension's stop return.
func newOSVIngestExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), stop func(context.Context) error, err error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &osvingest.BootstrapWorker{Store: store})
	river.AddWorker(workers, &osvingest.DeltaSyncWorker{Store: store})

	// coordinatorWorker needs the very client it's about to be registered
	// on, to enqueue the per-ecosystem DeltaSyncArgs jobs it fans out —
	// held as a concrete pointer here (river.AddWorker registers this
	// exact instance, not a copy) so Enqueuer can be set once client
	// exists below, strictly before client.Start(ctx) — no worker
	// goroutine can call Work before Start, so there's no race, but the
	// ordering itself is load-bearing: do not move the Enqueuer
	// assignment after Start.
	coordinatorWorker := &osvingest.DeltaSyncCoordinatorWorker{Store: store}
	river.AddWorker(workers, coordinatorWorker)

	client, err := jobqueue.New(jobqueuePool, workers, osvingest.Queues, tp, logger, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build osv ingest job queue client: %w", err)
	}
	coordinatorWorker.Enqueuer = client

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(deltaSyncCoordinatorInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return osvingest.DeltaSyncCoordinatorArgs{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, nil, fmt.Errorf("start osv ingest job queue client: %w", err)
	}

	extend := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		osvingest.RegisterRoutes(admin, store, client, entitlementChecker, deps.OrgAccess)
	}

	return extend, client.Stop, nil
}
