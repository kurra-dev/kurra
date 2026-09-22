package cache

import (
	"fmt"
	"sync/atomic"
	"testing"
)

// BenchmarkSingleflightGroup_ConcurrentGet_SameKey measures singleflightGroup's
// contention when every concurrent caller coalesces onto the very same
// key — the shared global mu (singleflight.go) is only ever held for an
// O(1) map read/write, never across fn's execution, so this should scale
// with GOMAXPROCS rather than serializing on the mutex — see
// the performance review checklist Phase 1's "Mutex/lock contention"
// item.
func BenchmarkSingleflightGroup_ConcurrentGet_SameKey(b *testing.B) {
	g := newSingleflightGroup()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = g.Do("same-key", func() error { return nil })
		}
	})
}

// BenchmarkSingleflightGroup_ConcurrentGet_DistinctKeys is the same
// contention probe as _SameKey, but every call has its own key (no
// coalescing opportunity at all) — the realistic shape of fan-out across
// many different cold artifacts at once, exercising the map's insert/
// delete churn under concurrent access rather than the wg.Wait() path.
func BenchmarkSingleflightGroup_ConcurrentGet_DistinctKeys(b *testing.B) {
	g := newSingleflightGroup()
	b.ReportAllocs()
	var counter atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := counter.Add(1)
			key := fmt.Sprintf("key-%d", n)
			_ = g.Do(key, func() error { return nil })
		}
	})
}
