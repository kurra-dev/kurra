package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage/reaper"
)

// newRubyGemsReaperExtension schedules the periodic removal of pending
// RubyGems version rows (and the content they own) that crashed pushes left
// behind (internal/rubygemspackage/reaper). It checks no entitlement.
func newRubyGemsReaperExtension(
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
