//go:build enterprise

package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/uptrace/bun"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/enterprise/advisoryquarantine"
	advisoryquarantinepg "github.com/kurra-dev/kurra/enterprise/advisoryquarantine/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newOSVQuarantineSweepExtension wires up a recurring walk of every
// cached cargo/go/maven/nuget (name, version) kurra has ever cached
// (across every tenant — internal/catalog.Reader.ListDistinctVersions),
// re-evaluating each one against kurra's own OSV.dev sync
// (enterprise/advisoryquarantine.Sweep) — the proactive twin of
// newAdvisoryQuarantineExtension's own checkFirstPullOSV compute-on-miss
// path, catching an artifact cached before its OSV advisory existed. See
// enterprise/advisoryquarantine/sweep.go's package doc for the full "why
// a sweep, not a reactive hook" reasoning.
//
// Builds its own *advisoryquarantine.Store/*advisoryquarantine.Evaluator
// rather than reusing newAdvisoryQuarantineExtension's — main.go itself
// carries no build tag, so it can never hold a concrete
// enterprise/advisoryquarantine type between two enterprise-tagged
// functions; see newAdvisoryQuarantineExtension's own doc for why that's
// harmless (Evaluator carries no state beyond the fields both instances
// build identically from the same database/tenancyStore/orgStore/
// entitlementChecker/auditLogger).
//
// Builds its own dedicated River client (jobqueue.New) over the same
// jobqueuePool main.go already opened, rather than sharing the riverui-
// only client built later in main.go — same reasoning as
// newAdvisorySweepExtension's/newOSVIngestExtension's doc comments.
//
// stop must be called during shutdown to let an in-flight sweep batch
// finish before the process exits — same shape and caller contract as
// newAdvisorySweepExtension's own stop return.
func newOSVQuarantineSweepExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	database *bun.DB,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	osvStore osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	interval time.Duration,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	store := advisoryquarantinepg.New(database)
	settings := tenancy.NewCachedEffectiveSettings(tenancyStore, orgStore)
	evaluator := &advisoryquarantine.Evaluator{Store: store, Settings: settings, Entitlement: entitlementChecker, AuditLogger: auditLogger}

	workers := river.NewWorkers()
	river.AddWorker(workers, &advisoryquarantine.SweepWorker{
		Reader:    catalogReader,
		Tenants:   tenancyStore,
		OSVStore:  osvStore,
		Evaluator: evaluator,
		Logger:    logger,
	})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build osv quarantine sweep job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return advisoryquarantine.SweepArgs{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start osv quarantine sweep job queue client: %w", err)
	}

	return client.Stop, nil
}
