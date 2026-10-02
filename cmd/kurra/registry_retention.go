package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/retention"
)

// newRegistryRetentionExtension schedules the periodic purge of removed
// registries past their retention (internal/registries/retention). It
// purges through the same registries.Purger as the admin purge endpoint
// and checks no entitlement, so it keeps running under a license lapse.
//
// It builds its own River client over jobqueuePool, like
// newAdvisorySweepExtension. stop lets an in-flight run finish at shutdown.
func newRegistryRetentionExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	store registries.Store,
	content registries.ContentResolver,
	invalidator registries.Invalidator,
	hooks []registries.PurgeHook,
	auditor retention.Auditor,
	interval time.Duration,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	job := (&retention.Job{
		Source:  store,
		Purger:  registries.Purger{Store: store, Content: content, Invalidator: invalidator, Hooks: hooks},
		Auditor: auditor,
	}).WithMetrics(mp)

	workers := river.NewWorkers()
	river.AddWorker(workers, &retention.Worker{Job: job})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build registry retention job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return retention.Args{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start registry retention job queue client: %w", err)
	}
	return client.Stop, nil
}
