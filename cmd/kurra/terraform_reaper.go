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
	"github.com/kurra-dev/kurra/internal/terraformpackage/reaper"
)

// newTerraformReaperExtension schedules the periodic removal of pending
// Terraform module and provider version rows (and the objects they own) that
// crashed uploads left behind (internal/terraformpackage/reaper). It checks no
// entitlement.
//
// It builds its own River client over jobqueuePool, like
// newNuGetReaperExtension. stop lets an in-flight run finish at shutdown.
func newTerraformReaperExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	sources []reaper.Source,
	content registries.ContentResolver,
	auditor reaper.Auditor,
	grace, interval time.Duration,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	job := (&reaper.Job{Sources: sources, Content: content, Auditor: auditor, Grace: grace}).WithMetrics(mp)

	workers := river.NewWorkers()
	river.AddWorker(workers, &reaper.Worker{Job: job})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build terraform reaper job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return reaper.Args{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start terraform reaper job queue client: %w", err)
	}
	return client.Stop, nil
}
