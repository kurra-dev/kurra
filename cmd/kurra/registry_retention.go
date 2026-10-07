package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/retention"
)

// newRegistryRetentionExtension schedules the periodic purge of removed
// registries past their retention (internal/registries/retention). It
// purges through the same registries.Purger as the admin purge endpoint
// and checks no entitlement, so it keeps running under a license lapse.
func newRegistryRetentionExtension(
	reg *jobqueue.Registry,
	store registries.Store,
	content registries.ContentResolver,
	invalidator registries.Invalidator,
	hooks []registries.PurgeHook,
	auditor retention.Auditor,
	interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&retention.Job{
		Source:  store,
		Purger:  registries.Purger{Store: store, Content: content, Invalidator: invalidator, Hooks: hooks},
		Auditor: auditor,
	}).WithMetrics(mp)

	jobqueue.Register(reg, &retention.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return retention.Args{} })
}
