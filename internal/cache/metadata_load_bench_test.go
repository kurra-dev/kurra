package cache

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// metadataUpstreamLatency is the round trip the fake upstream adds to every
// metadata request, a typical public registry seen from a cloud region.
const metadataUpstreamLatency = 20 * time.Millisecond

// latencyMetadataAdapter answers every metadata request after a fixed delay:
// a 304 when the request carries the document's ETag, else the document.
type latencyMetadataAdapter struct {
	fakeAdapter
	delay time.Duration
	doc   []byte
	calls loadtest.Counter
}

func (f *latencyMetadataAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, _ *registry.Credential, etag string) (registry.MetadataResult, error) {
	f.calls.Add(1)
	t := time.NewTimer(f.delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return registry.MetadataResult{}, ctx.Err()
	case <-t.C:
	}
	current := `"` + art.Name + `"`
	if etag == current {
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: f.doc, ContentType: "application/json", ETag: current}, nil
}

var _ registry.MetadataAdapter = (*latencyMetadataAdapter)(nil)

// newMetadataBench returns a gateway with no upstream rate limit (the
// upstream round trip is what is measured), an adapter with
// metadataUpstreamLatency, and docs artifacts already fetched once.
func newMetadataBench(b *testing.B, docs int, freshness time.Duration) (*Gateway, *latencyMetadataAdapter, []registry.Artifact) {
	b.Helper()
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	gw := New(storagetest.Shared{Store: memstore.New()}, append(metadataBenchOptions(freshness), WithUpstreamRateLimit(0, 0), WithGoroutines(group))...)
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = group.Wait(ctx)
	})
	adapter := &latencyMetadataAdapter{
		fakeAdapter: fakeAdapter{name: "npm"},
		delay:       metadataUpstreamLatency,
		doc:         []byte(`{"name":"pkg","versions":{` + strings.Repeat(`"1.0.0":{},`, 300) + `"2.0.0":{}}}`),
	}
	arts := make([]registry.Artifact, docs)
	var failed atomic.Int64
	var wg sync.WaitGroup
	for i := range arts {
		arts[i] = registry.Artifact{Ecosystem: "npm", Name: "pkg-" + strconv.Itoa(i)}
		wg.Go(func() {
			if _, err := gw.FetchMetadataLiveStale(context.Background(), metadataBenchPrincipal, arts[i], adapter); err != nil {
				failed.Add(1)
			}
		})
	}
	wg.Wait()
	if failed.Load() > 0 {
		b.Fatalf("%d documents failed to warm", failed.Load())
	}
	adapter.calls.Reset()
	return gw, adapter, arts
}

var metadataBenchPrincipal = auth.Principal{TenantID: "t1", OrganizationID: "o1"}

// metadataBenchRead reads arts round robin and fails on anything but a 200.
func metadataBenchRead(gw *Gateway, adapter registry.Adapter, arts []registry.Artifact) func(ctx context.Context) error {
	var next atomic.Int64
	return func(ctx context.Context) error {
		art := arts[int(next.Add(1))%len(arts)]
		res, err := gw.FetchMetadataLiveStale(ctx, metadataBenchPrincipal, art, adapter)
		if err != nil {
			return err
		}
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("status %d", res.StatusCode)
		}
		return nil
	}
}

// BenchmarkMetadataLive_Warm reads metadata documents every one of which was
// fetched a moment before, from a pool of concurrent clients: many distinct
// documents, and one hot document every client asks for. upstream-calls/op is
// how many upstream requests each read cost.
func BenchmarkMetadataLive_Warm(b *testing.B) {
	for _, docs := range []struct {
		name  string
		count int
	}{{"many", 1024}, {"hot", 1}} {
		for _, workers := range []int{1, 16, 64, 256} {
			b.Run(fmt.Sprintf("docs=%s/workers=%d", docs.name, workers), func(b *testing.B) {
				gw, adapter, arts := newMetadataBench(b, docs.count, defaultBenchFreshness)
				loadtest.Run(b, workers, metadataBenchRead(gw, adapter, arts))
				adapter.calls.ReportPerOp(b, "upstream-calls/op")
			})
		}
	}
}

// BenchmarkMetadataLive_Expiring keeps reading 64 documents whose freshness
// lifetime is a few times the upstream round trip, so each expires many times
// during the run. upstream-calls/s is to be compared with documents divided by
// the lifetime; p99-ms shows whether readers wait for the revalidations.
func BenchmarkMetadataLive_Expiring(b *testing.B) {
	const docs = 64
	const freshness = 100 * time.Millisecond
	for _, workers := range []int{16, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			gw, adapter, arts := newMetadataBench(b, docs, freshness)
			start := time.Now()
			loadtest.Run(b, workers, metadataBenchRead(gw, adapter, arts))
			elapsed := time.Since(start)
			adapter.calls.ReportPerOp(b, "upstream-calls/op")
			b.ReportMetric(float64(adapter.calls.Load())/elapsed.Seconds(), "upstream-calls/s")
		})
	}
}
