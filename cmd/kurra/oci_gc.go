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
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/gc"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newOCIGarbageCollectionExtension schedules the periodic housekeeping of
// hosted Docker and Helm registries (internal/ociregistry/gc): expired upload sessions,
// purging of removed images past their retention, untagged cleanup, blob
// collection and the deletion of the objects of all of it. It checks no
// entitlement.
//
// It builds its own River client over jobqueuePool, like the pending reapers.
// stop lets an in-flight run finish at shutdown.
func newOCIGarbageCollectionExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	lister gc.Lister,
	meta ociregistry.MetaStore,
	content registries.ContentResolver,
	auditor gc.Auditor,
	onPurged func(context.Context, registries.Registry, []ociregistry.RepoManifest),
	interval time.Duration,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	job := (&gc.Job{Registries: lister, Meta: meta, Content: content, Auditor: auditor, OnPurged: onPurged}).WithMetrics(mp)

	workers := river.NewWorkers()
	river.AddWorker(workers, &gc.Worker{Job: job})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build oci garbage collection job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return gc.Args{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start oci garbage collection job queue client: %w", err)
	}
	return client.Stop, nil
}
