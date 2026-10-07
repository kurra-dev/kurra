package main

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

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
func newOCIGarbageCollectionExtension(
	reg *jobqueue.Registry,
	lister gc.Lister,
	meta ociregistry.MetaStore,
	content registries.ContentResolver,
	auditor gc.Auditor,
	onPurged func(context.Context, registries.Registry, []ociregistry.RepoManifest),
	interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&gc.Job{Registries: lister, Meta: meta, Content: content, Auditor: auditor, OnPurged: onPurged}).WithMetrics(mp)

	jobqueue.Register(reg, &gc.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return gc.Args{} })
}
