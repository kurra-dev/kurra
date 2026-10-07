package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/aptpackage/reaper"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
)

// newAptReaperExtension schedules the periodic deletion of the .deb files of
// hosted apt registries that no package references
// (internal/aptpackage/reaper). It checks no entitlement.
func newAptReaperExtension(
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
