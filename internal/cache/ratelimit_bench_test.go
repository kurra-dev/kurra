package cache

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// limiterBenchAdapter is an upstream with a fixed round-trip time that counts
// the requests that reach it. Metadata requests are answered 304, as a
// revalidation of an unchanged document is.
type limiterBenchAdapter struct {
	latency     time.Duration
	fetches     loadtest.Counter
	metaFetches loadtest.Counter
}

func (a *limiterBenchAdapter) Name() string { return "npm" }

func (a *limiterBenchAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	a.fetches.Add(1)
	time.Sleep(a.latency)
	return io.NopCloser(strings.NewReader("tarball")), nil
}

func (a *limiterBenchAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	a.metaFetches.Add(1)
	time.Sleep(a.latency)
	return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
}

const (
	// The limiter binds well below what the workers ask for, and the bound is
	// short, so a run measures refusals rather than sleeping out real waits.
	limiterBenchRate    = 50
	limiterBenchBurst   = 5
	limiterBenchMaxWait = 200 * time.Millisecond
	limiterBenchLatency = time.Millisecond
)

func limiterBenchGateway(b *testing.B) (*Gateway, *limiterBenchAdapter) {
	b.Helper()
	// A stale copy served is logged; at this rate that is noise.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })

	gw := New(storagetest.Shared{Store: memstore.New()},
		WithUpstreamRateLimit(limiterBenchRate, limiterBenchBurst),
		WithUpstreamMaxWait(limiterBenchMaxWait))
	return gw, &limiterBenchAdapter{latency: limiterBenchLatency}
}

var limiterBenchPrincipal = auth.Principal{TenantID: "t1"}

func fetchColdArtifact(ctx context.Context, gw *Gateway, adapter registry.Adapter, n int64) error {
	art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("pkg-%d", n), Version: "1.0.0", Path: fmt.Sprintf("pkg-%d.tgz", n)}
	rc, _, err := gw.FetchWithAdapter(ctx, limiterBenchPrincipal, art, adapter)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, rc)
	return rc.Close()
}

// Many different cold artifacts at once from one tenant and upstream, more
// than the rate limit admits. A request the limiter cannot admit within the
// bound is refused; how long that refusal takes shows in the latency tail.
func BenchmarkUpstreamLimiter_ColdArtifacts(b *testing.B) {
	for _, workers := range []int{16, 64, 256} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			gw, adapter := limiterBenchGateway(b)
			var next atomic.Int64
			loadtest.Run(b, workers, func(ctx context.Context) error {
				return fetchColdArtifact(ctx, gw, adapter, next.Add(1))
			})
			adapter.fetches.ReportPerOp(b, "upstream-calls/op")
		})
	}
}

// Revalidations of cached package documents and cold artifact fetches for one
// tenant and upstream, seven revalidations to every fetch. A revalidation the
// limiter refuses is answered from the cached copy. The shares show whether
// either kind of request is starved of upstream calls by the other.
func BenchmarkUpstreamLimiter_MixedMetadataAndArtifacts(b *testing.B) {
	const docs = 256
	const workers = 64
	gw, adapter := limiterBenchGateway(b)
	for i := range docs {
		key := limiterBenchPrincipal.TenantID + ":" + metaBenchArtifact(i).CacheKey()
		gw.metaCache.set(key, cachedMetadata{etag: "v1", body: []byte("{}"), contentType: "application/json", fetchedAt: time.Now()})
	}

	var next atomic.Int64
	var metaOps, artifactOps, artifactOK loadtest.Counter
	loadtest.Run(b, workers, func(ctx context.Context) error {
		n := next.Add(1)
		if n%8 != 0 {
			metaOps.Add(1)
			_, err := gw.FetchMetadataLiveStale(ctx, limiterBenchPrincipal, metaBenchArtifact(int(n%docs)), adapter)
			return err
		}
		artifactOps.Add(1)
		err := fetchColdArtifact(ctx, gw, adapter, n)
		if err == nil {
			artifactOK.Add(1)
		}
		return err
	})
	b.ReportMetric(share(adapter.metaFetches.Load(), metaOps.Load()), "meta-upstream-share")
	b.ReportMetric(share(artifactOK.Load(), artifactOps.Load()), "artifact-ok-share")
	adapter.metaFetches.ReportPerOp(b, "meta-upstream-calls/op")
	adapter.fetches.ReportPerOp(b, "artifact-upstream-calls/op")
}

// limiterBenchRegistryID is the mirror registry the registry benchmarks fetch
// through.
const limiterBenchRegistryID = "00000000-0000-4000-8000-000000000001"

// limiterBenchCredentialID is the upstream credential the credential cases'
// mirror fetches with.
const limiterBenchCredentialID = "00000000-0000-4000-8000-000000000002"

// credentialedBenchAdapter is limiterBenchAdapter that takes a credential,
// so a fetch through it goes out with the mirror's.
type credentialedBenchAdapter struct{ *limiterBenchAdapter }

func (a credentialedBenchAdapter) FetchWithCredential(ctx context.Context, art registry.Artifact, _ registry.Credential) (io.ReadCloser, error) {
	return a.Fetch(ctx, art)
}

// registryBenchCase is a mirror registry: without a credential (as before
// credentials had limits), or with one, rate-limited when limit is set.
type registryBenchCase struct {
	name       string
	credential bool
	limit      *upstreamcred.RateLimit
}

// registryBenchCases: a mirror without a credential, and with one that has
// no limit, a limit below the operator's (limiterBenchRate) and one above it.
var registryBenchCases = []registryBenchCase{
	{name: "limit=none"},
	{name: "credential=unlimited", credential: true},
	{name: "credential=below", credential: true, limit: &upstreamcred.RateLimit{RequestsPerSecond: limiterBenchRate / 5, Burst: limiterBenchBurst}},
	{name: "credential=above", credential: true, limit: &upstreamcred.RateLimit{RequestsPerSecond: limiterBenchRate * 20, Burst: limiterBenchBurst * 20}},
}

// Cold artifacts fetched through one mirror registry by 64 workers, more than
// the operator's limit admits. upstream-calls/op shows the share the registry
// gets.
func BenchmarkUpstreamLimiter_MirrorRegistry(b *testing.B) {
	for _, c := range registryBenchCases {
		b.Run(c.name, func(b *testing.B) {
			gw, inner := limiterBenchGateway(b)
			var adapter registry.Adapter = inner
			credentialID := ""
			if c.credential {
				creds := &limitedCredentials{creds: map[string]upstreamcred.Resolved{}}
				creds.set(limiterBenchCredentialID, c.limit)
				gw.UpstreamCredentials = creds
				adapter, credentialID = credentialedBenchAdapter{inner}, limiterBenchCredentialID
			}
			var next atomic.Int64
			loadtest.Run(b, 64, func(ctx context.Context) error {
				n := next.Add(1)
				art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("pkg-%d", n), Version: "1.0.0", Path: fmt.Sprintf("pkg-%d.tgz", n),
					RegistryID: limiterBenchRegistryID, UpstreamCredentialID: credentialID}
				rc, _, err := gw.FetchWithAdapter(ctx, limiterBenchPrincipal, art, adapter)
				if err != nil {
					return err
				}
				_, _ = io.Copy(io.Discard, rc)
				return rc.Close()
			})
			inner.fetches.ReportPerOp(b, "upstream-calls/op")
		})
	}
}

// The limiter's own cost per upstream call, from many goroutines at once,
// under limits that never bind.
func BenchmarkUpstreamLimiter_Wait(b *testing.B) {
	cases := []struct {
		name       string
		registryID string
		own        credentialBudget
	}{
		{name: "no-registry"},
		{name: "limit=none", registryID: limiterBenchRegistryID},
		{name: "credential=unbound", registryID: limiterBenchRegistryID, own: credentialBudget{id: limiterBenchCredentialID, limit: upstreamBudget{1e9, 1e9}}},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(1e9, 1e9))
			adapter := &limiterBenchAdapter{}
			art := registry.Artifact{Ecosystem: "npm", Name: "pkg", RegistryID: c.registryID}
			ctx := context.Background()
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if err := gw.waitUpstreamFor(ctx, UpstreamArtifact, limiterBenchPrincipal, art, adapter, c.own); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

func metaBenchArtifact(i int) registry.Artifact {
	return registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("doc-%d", i)}
}

func share(part, whole int64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}
