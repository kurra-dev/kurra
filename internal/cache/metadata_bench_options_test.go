package cache

import "time"

// defaultBenchFreshness is the freshness lifetime the warm-read benchmarks
// run with.
const defaultBenchFreshness = time.Minute

// metadataBenchOptions configures a benchmark gateway's metadata freshness,
// with a stale-while-revalidate window as long as the lifetime.
func metadataBenchOptions(freshness time.Duration) []Option {
	return []Option{WithMetadataFreshness(freshness, freshness)}
}
