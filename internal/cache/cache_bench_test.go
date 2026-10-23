package cache

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// benchArtifact and benchPrincipal are BenchmarkGateway_Fetch_*'s fixed
// input — an npm tarball is representative of the smallest realistic
// artifact shape (a few KB); the fetch-path bookkeeping cost this package
// measures is independent of body size.
var (
	benchPrincipal = auth.Principal{TenantID: "bench-tenant"}
	benchArtifact  = registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
)

func newBenchGateway(b *testing.B) (*Gateway, *fakeAdapter) {
	b.Helper()
	store := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "0123456789abcdef0123456789abcdef"} // 33 bytes, a stand-in tarball
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0)) // rps<=0 disables rate limiting — see WithUpstreamRateLimit's doc
	return gw, adapter
}

// BenchmarkGateway_Fetch_CacheHit isolates the in-process cost of a hit —
// no network/DB dependency (memstore) — Exists + checkReputation (nil,
// no-op) + checkBlocklist (nil, no-op) + Get. This is the fetch path's
// floor: any Gateway.Blocklist/Reputation implementation with real
// latency (see BenchmarkGateway_Fetch_CacheHit_WithBlocklistLatency below)
// adds directly on top of this number.
func BenchmarkGateway_Fetch_CacheHit(b *testing.B) {
	gw, adapter := newBenchGateway(b)
	ctx := context.Background()
	// Prime the cache once, outside the timed loop.
	rc, _, err := gw.FetchWithAdapter(ctx, benchPrincipal, benchArtifact, adapter)
	if err != nil {
		b.Fatal(err)
	}
	rc.Close()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rc, hit, err := gw.FetchWithAdapter(ctx, benchPrincipal, benchArtifact, adapter)
		if err != nil {
			b.Fatal(err)
		}
		if !hit {
			b.Fatal("expected a cache hit")
		}
		rc.Close()
	}
}

// BenchmarkGateway_Fetch_CacheHit_WithBlocklistLatency reproduces
// BenchmarkGateway_Fetch_CacheHit but with a Gateway.Blocklist wired in
// whose Check call costs realLatency — measured from a real Postgres
// round trip (see enterprise/artifactgovernance/postgres's
// BenchmarkStore_GetOverride_Miss and enterprise/advisoryblock/
// postgres's BenchmarkStore_GetVerdict_Miss, run against local dev-db).
// This quantifies, in this package's own units, what cmd/kurra's
// compositeBlocklistChecker (both stores composed) actually costs on
// every single cache-hit request in an enterprise build — see
// cache.go's checkBlocklist call in fetchMode's hit branch, and
// the performance review checklist Phase 0's "is that cost paid on
// cache hits too" question.
func BenchmarkGateway_Fetch_CacheHit_WithBlocklistLatency(b *testing.B) {
	// Sum of BenchmarkStore_GetOverride_Miss (artifactgovernance,
	// measured 461726 ns/op against local dev-db) + BenchmarkStore_
	// GetVerdict_Miss (advisoryblock,measured 433098 ns/op) — the
	// worst case for a cargo/go/maven/nuget fetch, which pays both
	// sequentially against local (same-host) Postgres; a real deployment's
	// network RTT to Postgres only adds to this. Kept as a benchmark-local
	// constant (not read from a file) so this benchmark runs standalone
	// without dev-db.
	const realLatency = 895 * time.Microsecond

	gw, adapter := newBenchGateway(b)
	gw.Blocklist = latencyBlocklistChecker{delay: realLatency}
	ctx := context.Background()
	rc, _, err := gw.FetchWithAdapter(ctx, benchPrincipal, benchArtifact, adapter)
	if err != nil {
		b.Fatal(err)
	}
	rc.Close()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rc, hit, err := gw.FetchWithAdapter(ctx, benchPrincipal, benchArtifact, adapter)
		if err != nil {
			b.Fatal(err)
		}
		if !hit {
			b.Fatal("expected a cache hit")
		}
		rc.Close()
	}
}

// latencyBlocklistChecker always allows, after sleeping delay — a stand-in
// for a real Postgres-backed BlocklistChecker's round-trip cost, without
// needing dev-db for BenchmarkGateway_Fetch_CacheHit_WithBlocklistLatency
// to run.
type latencyBlocklistChecker struct{ delay time.Duration }

func (c latencyBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	time.Sleep(c.delay)
	return policy.Verdict{Decision: policy.Allow}, nil
}

// BenchmarkGateway_Fetch_CacheMiss isolates the in-process cost of a full
// miss-then-populate cycle against memstore — no real upstream network
// call (fakeAdapter), so this measures Gateway's own bookkeeping
// (Exists, singleflight, rate limiter, hashing, Put) not upstream
// latency.
func BenchmarkGateway_Fetch_CacheMiss(b *testing.B) {
	ctx := context.Background()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		gw, adapter := newBenchGateway(b)
		art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("pkg-%d", i), Version: "1.0.0", Path: fmt.Sprintf("pkg-%d-1.0.0.tgz", i)}
		b.StartTimer()

		rc, hit, err := gw.FetchWithAdapter(ctx, benchPrincipal, art, adapter)
		if err != nil {
			b.Fatal(err)
		}
		if hit {
			b.Fatal("expected a cache miss")
		}
		rc.Close()
	}
}

// BenchmarkGateway_Fetch_ConcurrentMissSameKey drives high fan-out
// (parallelism) at the very same cold artifact, exercising singleflight
// coalescing under real concurrency — see the performance review checklist
// Phase 2. blockingAdapter would make this hang waiting for release, so
// this uses fakeAdapter (never blocks) — the point here is contention on
// Gateway.inflight/storage.Exists/singleflightGroup.mu under parallel
// callers racing for the same key, not upstream fan-in timing (that's
// TestGatewayFetch_CoalescesConcurrentMisses's job).
func BenchmarkGateway_Fetch_ConcurrentMissSameKey(b *testing.B) {
	ctx := context.Background()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		gw, adapter := newBenchGateway(b)
		art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("pkg-%d", i), Version: "1.0.0", Path: fmt.Sprintf("pkg-%d-1.0.0.tgz", i)}
		const fanOut = 50
		b.StartTimer()

		var wg sync.WaitGroup
		wg.Add(fanOut)
		for range fanOut {
			go func() {
				defer wg.Done()
				rc, _, err := gw.FetchWithAdapter(ctx, benchPrincipal, art, adapter)
				if err != nil {
					b.Error(err)
					return
				}
				rc.Close()
			}()
		}
		wg.Wait()

		b.StopTimer()
		if adapter.calls != 1 {
			b.Fatalf("expected singleflight to coalesce %d concurrent misses into 1 upstream fetch, got %d", fanOut, adapter.calls)
		}
		b.StartTimer()
	}
}
