package bucket

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/storage"
)

// slowBucketStore answers ResolveBucket after delay, like a database round
// trip, and counts the lookups.
type slowBucketStore struct {
	Store
	delay   time.Duration
	lookups loadtest.Counter
}

func (s *slowBucketStore) ResolveBucket(_ context.Context, tenantID string) (ResolvedBucket, error) {
	s.lookups.Add(1)
	time.Sleep(s.delay)
	return ResolvedBucket{Bucket: Bucket{TenantID: tenantID, Name: "b"}}, nil
}

// BenchmarkResolverExpiry resolves one tenant's store from many clients while
// its cached row keeps going away, every expireEvery calls, as it does when
// the TTL runs out under load. expire=1000 drops the row more often than a
// lookup takes, a stress shape; expire=200000 keeps the ratio of cache
// lifetime to lookup time closer to production's.
func BenchmarkResolverExpiry(b *testing.B) {
	restore := newStore
	newStore = func(context.Context, STSSource, time.Duration, ResolvedBucket) (storage.Store, error) {
		return &countingFakeStore{}, nil
	}
	b.Cleanup(func() { newStore = restore })

	for _, expireEvery := range []int64{1000, 200000} {
		for _, workers := range []int{1, 16, 64, 256} {
			b.Run(fmt.Sprintf("expire=%d/workers=%d", expireEvery, workers), func(b *testing.B) {
				store := &slowBucketStore{delay: time.Millisecond}
				r := NewResolver(store, NewClientCache(nil, time.Minute))
				var next atomic.Int64
				loadtest.Run(b, workers, func(ctx context.Context) error {
					if next.Add(1)%expireEvery == 0 {
						r.Invalidate("t1")
					}
					_, _, err := r.ResolveStore(ctx, "t1")
					return err
				})
				store.lookups.ReportPerOp(b, "store-calls/op")
			})
		}
	}
}
