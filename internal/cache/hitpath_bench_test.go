package cache

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// latencyStore adds a fixed round-trip time to every storage request, as a
// remote object store does.
type latencyStore struct {
	*memstore.Store
	rtt time.Duration
}

func (s latencyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	time.Sleep(s.rtt)
	return s.Store.Get(ctx, key)
}

func (s latencyStore) Exists(ctx context.Context, key string) (bool, error) {
	time.Sleep(s.rtt)
	return s.Store.Exists(ctx, key)
}

func (s latencyStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	time.Sleep(s.rtt)
	return s.Store.Stat(ctx, key)
}

func benchHit(b *testing.B, opts DeliverOptions) {
	b.Helper()
	store := latencyStore{Store: memstore.New(), rtt: 2 * time.Millisecond}
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	gw := robustnessGateway(b, store, adapter)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		d, err := gw.Deliver(context.Background(), robustnessPrincipal, robustnessArtifact, adapter, opts)
		if err != nil {
			b.Fatal(err)
		}
		_ = d.Body.Close()
	}
}

// A streamed hit: one storage request, the read.
func BenchmarkHit_StreamedWithOneStorageRequest(b *testing.B) {
	benchHit(b, DeliverOptions{})
}

// The same hit when the delivery path must ask for the size first, as a
// redirect does (this store cannot presign, so it then streams): two requests.
func BenchmarkHit_StatThenGet(b *testing.B) {
	benchHit(b, DeliverOptions{Redirect: true})
}
