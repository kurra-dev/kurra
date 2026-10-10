package cache

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// BenchmarkCachedBlocklist_HitParallel is the blocklist cache as every cached
// download sees it: a warm entry, many goroutines, keys spread over a working
// set. It is the contention probe for the cache's lock.
func BenchmarkCachedBlocklist_HitParallel(b *testing.B) {
	c := NewCachedBlocklistChecker(allowAll{})
	const keys = 4096
	arts := make([]registry.Artifact, keys)
	for i := range arts {
		arts[i] = registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("pkg-%d", i), Version: "1.0.0", Path: fmt.Sprintf("pkg-%d-1.0.0.tgz", i)}
		if _, err := c.Check(context.Background(), robustnessPrincipal, arts[i]); err != nil {
			b.Fatal(err)
		}
	}
	var next atomic.Int64
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		i := int(next.Add(1)) * 7919
		for pb.Next() {
			i++
			v, err := c.Check(context.Background(), robustnessPrincipal, arts[i%keys])
			if err != nil || v.Decision != policy.Allow {
				b.Error(err)
				return
			}
		}
	})
}
