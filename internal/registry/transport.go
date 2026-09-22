package registry

import "net/http"

// upstreamMaxIdleConnsPerHost and upstreamMaxIdleConns tune
// NewUpstreamHTTPClient's *http.Transport well above net/http's own
// defaults (2 and 100 respectively) — see the 2026-09-22 performance audit
// Finding 2 and BenchmarkUpstreamFetch_DefaultClient_ConcurrentSameHost/
// _TunedClient_ConcurrentSameHost (transport_bench_test.go), which
// measured the default's MaxIdleConnsPerHost=2 costing ~93% more latency
// and ~78% more allocation under realistic concurrent same-host fan-out
// — kurra's actual shape when several tenants' cold misses converge on
// one popular upstream (registry.npmjs.org, pypi.org, ...) at once.
const (
	upstreamMaxIdleConnsPerHost = 100
	upstreamMaxIdleConns        = 500
)

// NewUpstreamHTTPClient returns an *http.Client tuned for kurra's real
// upstream-fetch shape, for use in place of http.DefaultClient by every
// internal/registry/* adapter. Clones http.DefaultTransport rather than
// building one from scratch, so every other stdlib default (dial/TLS
// timeouts, HTTP/2 support, proxy-from-environment) is preserved —
// MaxIdleConnsPerHost/MaxIdleConns are the only two settings this
// changes.
//
// Callers should construct one shared instance and reuse it across every
// adapter — a *http.Transport's connection pool only helps if it's
// actually shared across calls, not rebuilt per request or per adapter.
func NewUpstreamHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = upstreamMaxIdleConnsPerHost
	transport.MaxIdleConns = upstreamMaxIdleConns
	return &http.Client{Transport: transport}
}
