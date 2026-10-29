// Package loadtest runs a benchmark as a fixed number of concurrent clients
// and reports what a load test would: requests per second and latency
// percentiles, next to the usual ns/op. A benchmark that uses it is run like
// any other (`make bench PKG=...`), and `make bench-compare` puts two runs side
// by side, so a change that costs throughput or tail latency shows as a delta.
package loadtest

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Run calls op b.N times, spread across workers goroutines that each issue
// their next call as soon as the last one returns (a closed loop, like a pool
// of clients). It reports:
//
//   - req/s: completed calls per second of wall time;
//   - p50-ms, p99-ms, max-ms: per-call latency;
//   - errors/op: the share of calls that returned an error.
//
// An error does not fail the benchmark: a load test often expects refusals
// (a limiter answering 429, a stale copy served) and asserts on their share
// separately. op receives the benchmark's context.
func Run(b *testing.B, workers int, op func(ctx context.Context) error) {
	b.Helper()
	if workers < 1 {
		workers = 1
	}
	ctx := b.Context()
	var next, failed atomic.Int64
	lat := make([][]time.Duration, workers)
	var wg sync.WaitGroup

	b.ResetTimer()
	start := time.Now()
	for w := range workers {
		wg.Go(func() {
			own := make([]time.Duration, 0, b.N/workers+1)
			for next.Add(1) <= int64(b.N) {
				t := time.Now()
				if err := op(ctx); err != nil {
					failed.Add(1)
				}
				own = append(own, time.Since(t))
			}
			lat[w] = own
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	b.StopTimer()

	all := slices.Concat(lat...)
	slices.Sort(all)
	b.ReportMetric(float64(b.N)/elapsed.Seconds(), "req/s")
	b.ReportMetric(ms(percentile(all, 0.50)), "p50-ms")
	b.ReportMetric(ms(percentile(all, 0.99)), "p99-ms")
	b.ReportMetric(ms(percentile(all, 1)), "max-ms")
	b.ReportMetric(float64(failed.Load())/float64(b.N), "errors/op")
}

// Counter counts something per call that is not a duration: upstream
// requests, database round trips, storage requests. It is safe for
// concurrent use.
type Counter struct{ n atomic.Int64 }

// Add records delta occurrences.
func (c *Counter) Add(delta int64) { c.n.Add(delta) }

// Load returns the count so far.
func (c *Counter) Load() int64 { return c.n.Load() }

// Reset sets the count back to zero, typically before b.ResetTimer.
func (c *Counter) Reset() { c.n.Store(0) }

// ReportPerOp reports the count divided by b.N under unit, which by
// convention ends in "/op" (for example "upstream-calls/op").
func (c *Counter) ReportPerOp(b *testing.B, unit string) {
	b.Helper()
	b.ReportMetric(float64(c.n.Load())/float64(b.N), unit)
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(p*float64(len(sorted))+0.5) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
