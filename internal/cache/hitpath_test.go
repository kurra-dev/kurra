package cache

import (
	"context"
	"io"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// callCountingStore counts the requests the gateway makes to storage.
type callCountingStore struct {
	*memstore.Store
	calls atomic.Int32
}

func (s *callCountingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.calls.Add(1)
	return s.Store.Get(ctx, key)
}

func (s *callCountingStore) Exists(ctx context.Context, key string) (bool, error) {
	s.calls.Add(1)
	return s.Store.Exists(ctx, key)
}

func (s *callCountingStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	s.calls.Add(1)
	return s.Store.Stat(ctx, key)
}

// A cached object streamed to the client costs one request to storage: the
// read itself. Asking whether it exists first would double the latency a hit
// adds.
func TestDeliver_AStreamedHitCostsOneStorageRequest(t *testing.T) {
	store := &callCountingStore{Store: memstore.New()}
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := robustnessGateway(t, store, adapter)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("priming fetch: %v", err)
	}

	store.calls.Store(0)
	rc, hit, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if err != nil || !hit {
		t.Fatalf("hit = %v, err = %v", hit, err)
	}
	_ = rc.Close()
	if n := store.calls.Load(); n != 1 {
		t.Fatalf("a hit made %d storage requests, want 1", n)
	}
}
