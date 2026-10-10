package catalog

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// BenchmarkAccessBatcher_RecordParallel is the cost a cache hit pays to be
// counted: many goroutines, hits spread over a working set of objects.
func BenchmarkAccessBatcher_RecordParallel(b *testing.B) {
	batcher := NewAccessBatcher(&fakeRecorder{}, time.Hour)
	const keys = 4096
	names := make([]string, keys)
	for i := range names {
		names[i] = fmt.Sprintf("reg/u1/npm/pkg-%d/1.0.0", i)
	}
	var next atomic.Int64
	ctx := context.Background()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := int(next.Add(1)) * 7919
		for pb.Next() {
			i++
			_ = batcher.RecordAccess(ctx, names[i%keys])
		}
	})
}
