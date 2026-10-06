//go:build enterprise

package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/enterprise/osvingest"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// deltaSyncCoordinatorInterval is how often
// osvingest.DeltaSyncCoordinatorWorker fans out delta-sync jobs for every
// currently-enabled ecosystem. Fixed, not a Config field: it only ever
// fans out to ecosystems the operator configured, and an hourly cadence
// matching OSV's own update frequency needs no per-deployment tuning.
const deltaSyncCoordinatorInterval = time.Hour

// newOSVIngestExtension wires up the proactive OSV background sync
// engine — see enterprise/osvingest's package doc. store is main.go's
// own osv/postgres.Store instance, never a second Store.
//
// Proactive sync is deployment configuration, not an API: before the
// queue starts, osvingest.Reconcile enables exactly the ecosystems in
// ecosystems (KURRA_OSV_PROACTIVE_ECOSYSTEMS) and disables the rest,
// auditing each change as an operator action. The synced data is shared by
// every organization, so it runs only when the licence covers the whole
// deployment (entitlement.DeploymentHasFeature); the hourly coordinator
// re-checks that on every tick, so a licence that lapses or is revoked
// stops syncing without a restart.
//
// Builds its own dedicated River client (jobqueue.New) over the same
// jobqueuePool main.go already opened, with osvingest.Queues as its extra
// queues so these jobs never contend with river.QueueDefault's workers.
//
// stop must be called during shutdown to let an in-flight ingest batch
// finish before the process exits.
func newOSVIngestExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	ecosystems []string,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	licensed := func(ctx context.Context) (bool, error) {
		return entitlement.DeploymentHasFeature(ctx, entitlementChecker, entitlement.FeatureOSVProactiveSync)
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, &osvingest.BootstrapWorker{Store: store})
	river.AddWorker(workers, &osvingest.DeltaSyncWorker{Store: store})

	// The coordinator enqueues onto the client it is registered with, so
	// Enqueuer is set once client exists below, strictly before
	// client.Start: no worker can run before Start.
	coordinatorWorker := &osvingest.DeltaSyncCoordinatorWorker{Store: store, Licensed: licensed}
	river.AddWorker(workers, coordinatorWorker)

	client, err := jobqueue.New(jobqueuePool, workers, osvingest.Queues, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build osv ingest job queue client: %w", err)
	}
	coordinatorWorker.Enqueuer = client

	ok, err := licensed(ctx)
	if err != nil {
		return nil, fmt.Errorf("osv ingest licence check: %w", err)
	}
	if err := osvingest.Reconcile(ctx, store, client, auditLogger, ecosystems, ok); err != nil {
		return nil, fmt.Errorf("reconcile osv proactive sync: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(deltaSyncCoordinatorInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return osvingest.DeltaSyncCoordinatorArgs{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start osv ingest job queue client: %w", err)
	}
	return client.Stop, nil
}
