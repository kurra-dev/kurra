package main

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/stagingsweep"
)

// stagingSweepInterval is how often abandoned staged files are looked for.
const stagingSweepInterval = time.Hour

// newStagingSweepExtension schedules the removal of files a crashed fetch left
// staged (internal/stagingsweep). It is storage housekeeping and checks no
// entitlement.
func newStagingSweepExtension(
	reg *jobqueue.Registry,
	tenants stagingsweep.Tenants,
	registries stagingsweep.Registries,
	stores stagingsweep.Stores,
	mp metric.MeterProvider,
) {
	job := (&stagingsweep.Job{Tenants: tenants, Registries: registries, Stores: stores}).WithMetrics(mp)

	jobqueue.Register(reg, &stagingsweep.Worker{Job: job})
	reg.AddPeriodic(stagingSweepInterval, func() river.JobArgs { return stagingsweep.Args{} })
}
