package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage/reaper"
)

// newTerraformReaperExtension schedules the periodic removal of pending
// Terraform module and provider version rows (and the objects they own) that
// crashed uploads left behind (internal/terraformpackage/reaper). It checks no
// entitlement.
func newTerraformReaperExtension(
	reg *jobqueue.Registry,
	sources []reaper.Source,
	content registries.ContentResolver,
	auditor reaper.Auditor,
	grace, interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&reaper.Job{Sources: sources, Content: content, Auditor: auditor, Grace: grace}).WithMetrics(mp)

	jobqueue.Register(reg, &reaper.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return reaper.Args{} })
}
