package cache

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// slowBodyAdapter is an upstream that answers at once but takes 50 to 200 ms
// to send each artifact's body, as a large layer or tarball does. It tracks
// how many bodies are open at the upstream at once, from the request until
// the body is read to its end or closed.
type slowBodyAdapter struct {
	metaLatency time.Duration

	bodies      loadtest.Gauge
	metaCalls   loadtest.Gauge
	fetches     loadtest.Counter
	metaFetches loadtest.Counter
}

func (a *slowBodyAdapter) Name() string { return "npm" }

func (a *slowBodyAdapter) Fetch(_ context.Context, art registry.Artifact) (io.ReadCloser, error) {
	a.fetches.Add(1)
	a.bodies.Inc()
	return &slowBody{delay: slowBodyTime(art.Name), done: a.bodies.Dec}, nil
}

func (a *slowBodyAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	a.metaFetches.Add(1)
	a.metaCalls.Inc()
	defer a.metaCalls.Dec()
	time.Sleep(a.metaLatency)
	return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
}

// slowBodyTime spreads body times over 50, 100, 150 and 200 ms by name.
func slowBodyTime(name string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return time.Duration(1+h.Sum32()%4) * 50 * time.Millisecond
}

// slowBody sends its bytes after delay, and counts itself done at its end or
// when closed, whichever comes first.
type slowBody struct {
	delay time.Duration
	sent  bool
	once  sync.Once
	done  func()
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.sent {
		b.once.Do(b.done)
		return 0, io.EOF
	}
	time.Sleep(b.delay)
	b.sent = true
	return copy(p, "tarball"), nil
}

func (b *slowBody) Close() error {
	b.once.Do(b.done)
	return nil
}

// The gateway as a deployment runs it, except that a wait for the rate limit
// is bounded at two seconds so a run measures refusals rather than sleeping
// out long waits.
func slowBodyGateway(b *testing.B) (*Gateway, *slowBodyAdapter) {
	b.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })

	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamMaxWait(2*time.Second))
	return gw, &slowBodyAdapter{metaLatency: 5 * time.Millisecond}
}

func fetchSlowArtifact(ctx context.Context, gw *Gateway, principal auth.Principal, adapter registry.Adapter, n int64) error {
	art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("slow-%d", n), Version: "1.0.0", Path: fmt.Sprintf("slow-%d.tgz", n)}
	rc, _, err := gw.FetchWithAdapter(ctx, principal, art, adapter)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, rc)
	return rc.Close()
}

// Many different cold artifacts with slow bodies from one upstream, spread
// over tenants. max-inflight is the most bodies the upstream had open at once:
// what a limit on request starts alone leaves to grow with the rate and the
// body time.
func BenchmarkUpstreamInflight_SlowColdArtifacts(b *testing.B) {
	cases := []struct{ workers, tenants int }{{16, 1}, {64, 1}, {256, 1}, {256, 8}}
	for _, c := range cases {
		b.Run(fmt.Sprintf("workers=%d/tenants=%d", c.workers, c.tenants), func(b *testing.B) {
			gw, adapter := slowBodyGateway(b)
			principals := make([]auth.Principal, c.tenants)
			for i := range principals {
				principals[i] = auth.Principal{TenantID: fmt.Sprintf("t%d", i)}
			}
			var next atomic.Int64
			loadtest.Run(b, c.workers, func(ctx context.Context) error {
				n := next.Add(1)
				return fetchSlowArtifact(ctx, gw, principals[n%int64(c.tenants)], adapter, n)
			})
			adapter.bodies.ReportPeak(b, "max-inflight")
			adapter.fetches.ReportPerOp(b, "upstream-calls/op")
		})
	}
}

// Revalidations of cached package documents next to cold artifact fetches with
// slow bodies, for one tenant and upstream, one revalidation to every three
// fetches. The artifact fetches keep the upstream's bodies busy; meta-p99-ms
// shows whether a revalidation has to wait behind them.
func BenchmarkUpstreamInflight_MetadataBesideSlowArtifacts(b *testing.B) {
	const docs = 256
	const workers = 128
	gw, adapter := slowBodyGateway(b)
	principal := auth.Principal{TenantID: "t1"}
	for i := range docs {
		key := principal.TenantID + ":" + metaBenchArtifact(i).CacheKey()
		gw.metaCache.set(key, cachedMetadata{etag: "v1", body: []byte("{}"), contentType: "application/json", fetchedAt: time.Now()})
	}

	var next atomic.Int64
	var metaOps loadtest.Counter
	var metaLat, artifactLat loadtest.Latencies
	loadtest.Run(b, workers, func(ctx context.Context) error {
		n := next.Add(1)
		start := time.Now()
		if n%4 == 0 {
			metaOps.Add(1)
			_, err := gw.FetchMetadataLiveStale(ctx, principal, metaBenchArtifact(int(n%docs)), adapter)
			metaLat.Record(time.Since(start))
			return err
		}
		err := fetchSlowArtifact(ctx, gw, principal, adapter, n)
		artifactLat.Record(time.Since(start))
		return err
	})
	metaLat.Report(b, "meta")
	artifactLat.Report(b, "artifact")
	b.ReportMetric(share(adapter.metaFetches.Load(), metaOps.Load()), "meta-upstream-share")
	adapter.bodies.ReportPeak(b, "max-inflight")
	adapter.metaCalls.ReportPeak(b, "meta-max-inflight")
}
