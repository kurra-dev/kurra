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

// Gauge tracks a level that rises and falls, such as requests in flight, and
// remembers the highest it reached. It is safe for concurrent use.
type Gauge struct{ cur, peak atomic.Int64 }

// Inc raises the level by one.
func (g *Gauge) Inc() {
	n := g.cur.Add(1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			return
		}
	}
}

// Dec lowers the level by one.
func (g *Gauge) Dec() { g.cur.Add(-1) }

// Peak returns the highest level reached since the last Reset.
func (g *Gauge) Peak() int64 { return g.peak.Load() }

// Reset sets the peak back to the current level.
func (g *Gauge) Reset() { g.peak.Store(g.cur.Load()) }

// ReportPeak reports the peak under unit, such as "max-inflight".
func (g *Gauge) ReportPeak(b *testing.B, unit string) {
	b.Helper()
	b.ReportMetric(float64(g.Peak()), unit)
}

// Latencies collects the latencies of one class of calls in a mixed workload,
// which Run's own percentiles lump together. It is safe for concurrent use.
type Latencies struct {
	mu sync.Mutex
	d  []time.Duration
}

// Record adds one call's latency.
func (l *Latencies) Record(d time.Duration) {
	l.mu.Lock()
	l.d = append(l.d, d)
	l.mu.Unlock()
}

// Report reports the p50 and p99 as prefix-p50-ms and prefix-p99-ms.
func (l *Latencies) Report(b *testing.B, prefix string) {
	b.Helper()
	l.mu.Lock()
	all := slices.Clone(l.d)
	l.mu.Unlock()
	slices.Sort(all)
	b.ReportMetric(ms(percentile(all, 0.50)), prefix+"-p50-ms")
	b.ReportMetric(ms(percentile(all, 0.99)), prefix+"-p99-ms")
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(p*float64(len(sorted))+0.5) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
