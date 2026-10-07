package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/cargopackage/reaper"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newCargoReaperExtension schedules the periodic removal of pending Cargo
// version rows (and the content they own) that crashed publishes left behind
// (internal/cargopackage/reaper). It checks no entitlement.
func newCargoReaperExtension(
	reg *jobqueue.Registry,
	store reaper.Store,
	content registries.ContentResolver,
	auditor reaper.Auditor,
	grace, interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&reaper.Job{Store: store, Content: content, Auditor: auditor, Grace: grace}).WithMetrics(mp)

	jobqueue.Register(reg, &reaper.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return reaper.Args{} })
}
