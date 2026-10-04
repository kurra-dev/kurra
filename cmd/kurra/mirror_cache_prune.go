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

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries/cacheprune"
)

// newMirrorCachePruneExtension schedules the periodic eviction of cached files
// of mirror registries that nobody has fetched for a while
// (internal/registries/cacheprune). Evicting is safe at any time, since a
// mirror fetches an evicted file again when it is next asked for, so it checks
// no entitlement.
//
// It builds its own River client over jobqueuePool, like
// newRegistryRetentionExtension. stop lets an in-flight run finish at shutdown.
func newMirrorCachePruneExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	source catalog.Pruner,
	content cacheprune.ContentResolver,
	rules []cacheprune.Rule,
	interval time.Duration,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	job := (&cacheprune.Job{Source: source, Content: content, Rules: rules}).WithMetrics(mp)

	workers := river.NewWorkers()
	river.AddWorker(workers, &cacheprune.Worker{Job: job})

	client, err := jobqueue.New(jobqueuePool, workers, nil, tp, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("build mirror cache prune job queue client: %w", err)
	}

	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return cacheprune.Args{}, nil
		},
		nil,
	))

	if err := client.Start(ctx); err != nil {
		return nil, fmt.Errorf("start mirror cache prune job queue client: %w", err)
	}
	return client.Stop, nil
}

// apkCachePruneRules is the eviction policy of apk mirror caches: index files
// go quickly, packages after a long idle period.
func apkCachePruneRules(indexIdle, packagesIdle time.Duration) []cacheprune.Rule {
	return []cacheprune.Rule{
		{Name: "apk-index", Ecosystem: "apk", PathContains: "/APKINDEX.tar.gz", IdleAfter: indexIdle},
		{Name: "apk-packages", Ecosystem: "apk", PathExcludes: "/APKINDEX.tar.gz", IdleAfter: packagesIdle},
	}
}

// aptCachePruneRules is the eviction policy of apt mirror caches: by-hash
// index files go quickly, packages and source files after a long idle period.
func aptCachePruneRules(byHashIdle, filesIdle time.Duration) []cacheprune.Rule {
	return []cacheprune.Rule{
		{Name: "apt-by-hash", Ecosystem: "apt", PathContains: "/by-hash/", IdleAfter: byHashIdle},
		{Name: "apt-files", Ecosystem: "apt", PathExcludes: "/by-hash/", IdleAfter: filesIdle},
	}
}
