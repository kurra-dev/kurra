package cache

import (
	"fmt"
	"sync/atomic"
	"testing"
)

// BenchmarkMetadataCache_GetSet exercises metadataCache at realistic key
// cardinality (well above its default 4096-entry capacity, so every
// benchmark iteration's set() also evicts) — see
// the performance review checklist Phase 2.
func BenchmarkMetadataCache_GetSet(b *testing.B) {
	const cardinality = 20000
	c := newMetadataCache(4096)
	keys := make([]string, cardinality)
	for i := range keys {
		keys[i] = fmt.Sprintf("t1:npm:pkg-%d", i)
	}
	value := cachedMetadata{etag: `"abc123"`, body: []byte(`{"name":"pkg","versions":{}}`), contentType: "application/json"}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		key := keys[i%cardinality]
		c.set(key, value)
		c.get(key)
	}
}

// BenchmarkMetadataCache_GetSet_Parallel is the same access pattern under
// concurrent fan-out, to surface metadataCache.mu contention — it's a
// single mutex shared across every tenant+artifact's FetchMetadataLive
// call (see metadatacache.go's doc comment).
func BenchmarkMetadataCache_GetSet_Parallel(b *testing.B) {
	const cardinality = 20000
	c := newMetadataCache(4096)
	keys := make([]string, cardinality)
	for i := range keys {
		keys[i] = fmt.Sprintf("t1:npm:pkg-%d", i)
	}
	value := cachedMetadata{etag: `"abc123"`, body: []byte(`{"name":"pkg","versions":{}}`), contentType: "application/json"}

	b.ResetTimer()
	b.ReportAllocs()
	var i atomic.Int64
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := i.Add(1)
			key := keys[n%cardinality]
			c.set(key, value)
			c.get(key)
		}
	})
}
