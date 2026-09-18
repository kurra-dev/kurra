package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// newAdvisorySweepExtension wires up kurra's first periodic background
// job: a recurring walk of every npm (package, version) kurra has ever
// cached (across every tenant — internal/catalog.Reader.
// ListDistinctVersions), re-resolving each one's advisories through the
// same *advisory.Resolver every live npm audit request already goes
// through. See internal/advisory/sweep.go's package doc for the "why".
//
// OSS-core and unconditional (unlike newSBOMExtension and friends, this
// has no _oss.go/_enterprise.go split, no entitlement gate): every tier
// benefits from catching a newly-published CVE against a package nobody
// is actively auditing right now, same posture as advisoryResolver
// itself (see main.go's comment there). advisoryResolver.OnChange drives
// enterprise/advisoryquarantine's auto-quarantine off the "something
// changed" signal Resolver already exposes — see
// newAdvisoryQuarantineExtension and main.go's comment at the OnChange
// assignment, which MUST run before this function's call (it starts the
// worker goroutines that read OnChange).
//
// Builds its own dedicated River client (jobqueue.New) over the same
// jobqueuePool main.go already opened, rather than sharing the
// riverui-only client built later in main.go — same reasoning as
// newSBOMExtension's doc comment: this client actually runs a worker via
// Start, the riverui one is query-only, and River's job queue is fully
// DB-mediated so more than one client against the same database is a
// normal pattern.
//
// resolver is main.go's own advisoryResolver instance (Deps.Advisory) —
// never a second Resolver — so the sweep and every live proxyNpmSecurity
// request share one Store/TTL/OnChange configuration.
//
// stop must be called during shutdown to let an in-flight sweep batch
// finish before the process exits — same shape and caller contract as
// newSBOMExtension's stop return.
func newAdvisorySweepExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	reader catalog.Reader,
	resolver *advisory.Resolver,
	interval time.Duration,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &advisory.SweepWorker{
		Reader:   reader,
		Resolver: resolver,
	})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build advisory sweep job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return advisory.SweepArgs{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start advisory sweep job queue client: %w", err)
	}

	return client.Stop, nil
}
