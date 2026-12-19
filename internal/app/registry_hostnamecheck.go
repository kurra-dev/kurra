package app

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostnamecheck"
)

// hostnameVerifyCooldown is the least time between two DNS lookups made for
// one tenant by the admin API, so verifying cannot be used to hammer DNS.
const hostnameVerifyCooldown = 2 * time.Second

// newRegistryHostnameCheckExtension schedules the periodic recheck of the
// custom hostnames that were verified when claimed
// (internal/registries/hostnamecheck). It checks no entitlement: a name that
// stops pointing at its registry is released whatever the license says.
func newRegistryHostnameCheckExtension(
	reg *jobqueue.Registry,
	store registries.HostnameCheckStore,
	invalidator registries.Invalidator,
	auditor hostnamecheck.Auditor,
	interval, grace time.Duration,
	mp metric.MeterProvider,
) {
	job := (&hostnamecheck.Job{
		Source:      store,
		Verifier:    registries.NewDNSVerifier(nil, nil, 0),
		Invalidator: invalidator,
		Auditor:     auditor,
		Grace:       grace,
	}).WithMetrics(mp)

	jobqueue.Register(reg, &hostnamecheck.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return hostnamecheck.Args{} })
}
