package ratelimit

import (
	"fmt"
	"sync/atomic"
	"testing"
)

// BenchmarkTokenBucket_AllowParallel is the per-request cost of the limiter the
// front door runs on every request: many goroutines, keys spread over a set of
// tenants. It is the contention probe for the bucket map's lock.
func BenchmarkTokenBucket_AllowParallel(b *testing.B) {
	tb := NewTokenBucket()
	const keys = 1024
	names := make([]string, keys)
	for i := range names {
		names[i] = fmt.Sprintf("tenant:%d:upstream", i)
		tb.Allow(names[i], 1e9, 1e9)
	}
	var next atomic.Int64
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := int(next.Add(1)) * 7919
		for pb.Next() {
			i++
			tb.Allow(names[i%keys], 1e9, 1e9)
		}
	})
}
