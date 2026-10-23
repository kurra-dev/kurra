package app

import (
	"time"

	"github.com/riverqueue/river"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries/cacheprune"
)

// newMirrorCachePruneExtension schedules the periodic eviction of cached files
// of mirror registries that nobody has fetched for a while
// (internal/registries/cacheprune). Evicting is safe at any time, since a
// mirror fetches an evicted file again when it is next asked for, so it checks
// no entitlement.
func newMirrorCachePruneExtension(
	reg *jobqueue.Registry,
	source catalog.Pruner,
	content cacheprune.ContentResolver,
	rules []cacheprune.Rule,
	interval time.Duration,
	mp metric.MeterProvider,
) {
	job := (&cacheprune.Job{Source: source, Content: content, Rules: rules}).WithMetrics(mp)

	jobqueue.Register(reg, &cacheprune.Worker{Job: job})
	reg.AddPeriodic(interval, func() river.JobArgs { return cacheprune.Args{} })
}

// apkCachePruneRules is the eviction policy of apk mirror caches: index files
// go quickly, packages after a long idle period.
func apkCachePruneRules(indexIdle, packagesIdle time.Duration) []cacheprune.Rule {
	return []cacheprune.Rule{
		{Name: "apk-index", Ecosystem: ecosystem.Apk, PathContains: "/APKINDEX.tar.gz", IdleAfter: indexIdle},
		{Name: "apk-packages", Ecosystem: ecosystem.Apk, PathExcludes: "/APKINDEX.tar.gz", IdleAfter: packagesIdle},
	}
}

// aptCachePruneRules is the eviction policy of apt mirror caches: by-hash
// index files go quickly, packages and source files after a long idle period.
func aptCachePruneRules(byHashIdle, filesIdle time.Duration) []cacheprune.Rule {
	return []cacheprune.Rule{
		{Name: "apt-by-hash", Ecosystem: ecosystem.Apt, PathContains: "/by-hash/", IdleAfter: byHashIdle},
		{Name: "apt-files", Ecosystem: ecosystem.Apt, PathExcludes: "/by-hash/", IdleAfter: filesIdle},
	}
}
