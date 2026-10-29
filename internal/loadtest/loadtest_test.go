package loadtest

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	sorted := []time.Duration{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, tc := range []struct {
		p    float64
		want time.Duration
	}{{0.5, 5}, {0.99, 10}, {1, 10}, {0, 1}} {
		if got := percentile(sorted, tc.p); got != tc.want {
			t.Errorf("percentile(%v) = %v, want %v", tc.p, got, tc.want)
		}
	}
	if got := percentile(nil, 0.5); got != 0 {
		t.Errorf("percentile of nothing = %v, want 0", got)
	}
}

func TestGaugeKeepsPeak(t *testing.T) {
	var g Gauge
	g.Inc()
	g.Inc()
	g.Inc()
	g.Dec()
	g.Dec()
	g.Inc()
	if got := g.Peak(); got != 3 {
		t.Fatalf("peak = %d, want 3", got)
	}
	g.Reset()
	if got := g.Peak(); got != 2 {
		t.Fatalf("peak after reset = %d, want the current level 2", got)
	}
}

// Run makes exactly b.N calls whatever the worker count, and counts errors
// without failing.
func TestRunCallsExactlyN(t *testing.T) {
	for _, workers := range []int{0, 1, 7, 64} {
		var calls atomic.Int64
		res := testing.Benchmark(func(b *testing.B) {
			calls.Store(0)
			Run(b, workers, func(context.Context) error {
				if calls.Add(1)%2 == 0 {
					return errors.New("refused")
				}
				return nil
			})
			if got := calls.Load(); got != int64(b.N) {
				b.Fatalf("workers=%d: %d calls, want b.N=%d", workers, got, b.N)
			}
		})
		if res.N == 0 {
			t.Fatalf("workers=%d: benchmark did not run", workers)
		}
		if got := res.Extra["errors/op"]; got < 0.4 || got > 0.6 {
			t.Errorf("workers=%d: errors/op = %v, want about 0.5", workers, got)
		}
		if res.Extra["req/s"] <= 0 {
			t.Errorf("workers=%d: req/s not reported", workers)
		}
	}
}
