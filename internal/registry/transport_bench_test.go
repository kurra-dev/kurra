package registry_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// upstreamFixture stands in for a single real upstream host (e.g.
// registry.npmjs.org) — every request gets a small fixed body, no real
// artifact bytes involved, since this benchmark isolates connection-pool
// behavior, not I/O throughput.
func upstreamFixture(b *testing.B) *httptest.Server {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	b.Cleanup(srv.Close)
	return srv
}

// fetchAndDrain is one adapter.Fetch-shaped round trip: GET, read the body
// to completion, close — matching how every internal/registry/* adapter's
// Fetch consumes a response (io.ReadCloser handed back to Gateway, which
// tees it through storage — see cache.go's populate).
func fetchAndDrain(b *testing.B, client *http.Client, url string) {
	resp, err := client.Get(url)
	if err != nil {
		b.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

// BenchmarkUpstreamFetch_DefaultClient_ConcurrentSameHost drives
// concurrent fetches at one upstream host through http.DefaultClient —
// every internal/registry/{npm,pypi,maven,nuget,cargo,gomod,apt,terraform}
// adapter's New() constructor, and oci's fallback (internal/registry/oci/
// oci.go:139), all share this one *http.Client, which uses
// http.DefaultTransport's MaxIdleConnsPerHost = 2 — see
// the performance review checklist Phase 0's "connection pools that can
// silently cap throughput" item. With real concurrent fan-out to the same
// host (kurra's actual shape: many tenants' concurrent cold-miss requests
// for different artifacts from the same popular registry), only 2
// connections stay pooled — every request beyond that either queues for a
// pooled connection or pays a fresh dial, depending on Go's transport
// internals, rather than reusing a warm connection the way a properly
// sized pool would.
func BenchmarkUpstreamFetch_DefaultClient_ConcurrentSameHost(b *testing.B) {
	srv := upstreamFixture(b)
	client := http.DefaultClient

	b.ResetTimer()
	b.ReportAllocs()
	b.SetParallelism(4) // 4 * GOMAXPROCS concurrent callers — realistic cold-miss fan-out to one popular upstream.
	// Note: at higher parallelism (kurra's actual concurrent-tenant
	// fan-out is unbounded) this benchmark doesn't just get slower, it
	// fails outright — "dial tcp ...: connect: can't assign requested
	// address" (local ephemeral port exhaustion from constantly
	// opening/closing new connections instead of reusing 2 pooled ones).
	// That failure is itself evidence, not a benchmark bug: a
	// MaxIdleConnsPerHost of 2 under real concurrent fan-out is forcing a
	// fresh dial per request rather than connection reuse — see this
	// finding's writeup.
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			fetchAndDrain(b, client, srv.URL)
		}
	})
}

// BenchmarkUpstreamFetch_TunedClient_ConcurrentSameHost is the same
// workload against a *http.Client whose Transport raises
// MaxIdleConnsPerHost well above the fan-out level being driven — the
// fix candidate this audit's finding recommends, if this benchmark shows
// a measurable difference from the default-client benchmark above.
func BenchmarkUpstreamFetch_TunedClient_ConcurrentSameHost(b *testing.B) {
	srv := upstreamFixture(b)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 100
	client := &http.Client{Transport: transport}

	b.ResetTimer()
	b.ReportAllocs()
	b.SetParallelism(4)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			fetchAndDrain(b, client, srv.URL)
		}
	})
}
