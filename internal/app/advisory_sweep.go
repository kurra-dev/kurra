package app

import (
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// newAdvisorySweepExtension wires up kurra's first periodic background
// job: a recurring walk of every npm (package, version) kurra has ever
// cached (across every tenant — internal/catalog.Reader.
// ListDistinctVersions), re-resolving each one's advisories through the
// same *advisory.Resolver every live npm audit request already goes
// through. See internal/advisory/sweep.go's package doc for the "why".
//
// Core and unconditional (no entitlement gate): every tier
// benefits from catching a newly-published CVE against a package nobody
// is actively auditing right now. advisoryResolver.OnChange drives
// enterprise/advisoryblock's automatic blocking off the "something
// changed" signal Resolver already exposes; it MUST be set before the
// shared job client starts (it starts the worker goroutines that read
// OnChange).
//
// resolver is the shared advisoryResolver instance (Deps.Advisory) —
// never a second Resolver — so the sweep and every live proxyNpmSecurity
// request share one Store/TTL/OnChange configuration.
func newAdvisorySweepExtension(
	reg *jobqueue.Registry,
	reader catalog.Reader,
	resolver *advisory.Resolver,
	interval time.Duration,
) {
	jobqueue.Register(reg, &advisory.SweepWorker{
		Reader:   reader,
		Resolver: resolver,
	})
	reg.AddPeriodic(interval, func() river.JobArgs { return advisory.SweepArgs{} })
}
