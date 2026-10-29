package ratelimit

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
)

// BenchmarkTokenBucket_Contention is Allow and Wait under many goroutines over
// many keys:
//
//   - Allow and Wait: a rate high enough that no call waits, so this is the
//     cost of the bucket's locks;
//   - WaitPastDeadline: a spent bucket and a caller that can wait 2 ms for a
//     turn seconds away, so every call is refused.
func BenchmarkTokenBucket_Contention(b *testing.B) {
	const keys = 1024
	names := make([]string, keys)
	for i := range names {
		names[i] = fmt.Sprintf("tenant:%d:upstream", i)
	}
	ops := []struct {
		name string
		op   func(ctx context.Context, tb *TokenBucket, key string) error
	}{
		{"Allow", func(_ context.Context, tb *TokenBucket, key string) error {
			if ok, _, _ := tb.Allow(key, 1e9, 1e9); !ok {
				return errRefused
			}
			return nil
		}},
		{"Wait", func(ctx context.Context, tb *TokenBucket, key string) error {
			return tb.Wait(ctx, key, 1e9, 1e9)
		}},
		{"WaitPastDeadline", func(ctx context.Context, tb *TokenBucket, key string) error {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Millisecond)
			defer cancel()
			return tb.Wait(ctx, key, 0.1, 1)
		}},
	}
	for _, o := range ops {
		for _, workers := range []int{1, 16, 256} {
			b.Run(fmt.Sprintf("%s/workers=%d", o.name, workers), func(b *testing.B) {
				tb := NewTokenBucket()
				for _, k := range names {
					tb.Allow(k, 0.1, 1) // spends the burst of a slow bucket; a fast one refills at once
				}
				var next atomic.Int64
				loadtest.Run(b, workers, func(ctx context.Context) error {
					return o.op(ctx, tb, names[int(next.Add(1))%keys])
				})
			})
		}
	}
}

var errRefused = fmt.Errorf("refused")
