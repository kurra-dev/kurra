package cache

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// TestGatewayFetch_RateLimitIsolatesTenants checks that one tenant
// exhausting its upstream budget doesn't make another tenant wait on the
// same upstream.
func TestGatewayFetch_RateLimitIsolatesTenants(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "x"}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(1, 2)) // 1/s, burst 2 per tenant

	a := auth.Principal{TenantID: "tenant-a"}
	for _, name := range []string{"a1", "a2"} {
		art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + ".tgz"}
		if _, _, err := gw.FetchWithAdapter(context.Background(), a, art, adapter); err != nil {
			t.Fatalf("tenant a fetch %s: %v", name, err)
		}
	}

	start := time.Now()
	b := auth.Principal{TenantID: "tenant-b"}
	art := registry.Artifact{Ecosystem: "npm", Name: "b1", Version: "1.0.0", Path: "b1.tgz"}
	if _, _, err := gw.FetchWithAdapter(context.Background(), b, art, adapter); err != nil {
		t.Fatalf("tenant b fetch: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("tenant b waited %v behind tenant a's spent budget", elapsed)
	}
}

// TestUpstreamLimiter_GlobalCeilingCapsAllTenants checks the per-upstream
// ceiling still bounds the sum across tenants.
func TestUpstreamLimiter_GlobalCeilingCapsAllTenants(t *testing.T) {
	l := newUpstreamLimiter(1, 1)
	ctx := context.Background()

	for i := 0; i < int(globalCeilingFactor); i++ {
		if err := l.Wait(ctx, UpstreamArtifact, "tenant-"+strconv.Itoa(i), "registry.example", "registry.example", credentialBudget{}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if err := l.Wait(ctx, UpstreamArtifact, "tenant-extra", "registry.example", "registry.example", credentialBudget{}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("fresh tenant passed the spent global ceiling in %v", elapsed)
	}
}

// When the shared ceiling refuses a tenant that already had its own token, the
// tenant's token is given back, once.
func TestUpstreamLimiter_ACeilingRefusalGivesTheTenantTokenBack(t *testing.T) {
	cases := map[string]func() (context.Context, context.CancelFunc){
		"turn after the deadline": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		},
		"cancelled while queued": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		},
	}
	for name, ctxFor := range cases {
		t.Run(name, func(t *testing.T) {
			const rate, burst = 1, 3
			l := newUpstreamLimiter(rate, burst)
			tb := l.backend.(*ratelimit.TokenBucket)
			for i := range burst * globalCeilingFactor {
				if err := l.Wait(context.Background(), UpstreamArtifact, "other-"+strconv.Itoa(i), "up", "up", credentialBudget{}); err != nil {
					t.Fatal(err)
				}
			}
			const key = "tenant:t1:up"
			if ok, _, _ := tb.Allow(key, rate, burst); !ok { // t1 keeps 2 of 3
				t.Fatal("t1's first token")
			}

			ctx, cancel := ctxFor()
			defer cancel()
			if err := l.Wait(ctx, UpstreamArtifact, "t1", "up", "up", credentialBudget{}); err == nil {
				t.Fatal("the spent ceiling admitted t1")
			}
			for i := range 2 {
				if ok, _, _ := tb.Allow(key, rate, burst); !ok {
					t.Fatalf("token %d of t1's remaining 2 is gone: the refused call kept it", i+1)
				}
			}
			if ok, _, _ := tb.Allow(key, rate, burst); ok {
				t.Fatal("t1 has a third token: it was given back more than once")
			}
		})
	}
}

// A call the limiter cannot admit within the bound is refused at once, and told
// to come back when its turn would have come, not after the bound.
func TestCallUpstream_RefusedAtOnceWithTheTurnItWouldHaveHad(t *testing.T) {
	t.Run("the bound", func(t *testing.T) {
		// One token per 100 s: past the default 30 s bound.
		gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.01, 1))
		assertRefusedAtOnce(t, gw, upstreamCallFor(gw, adapter, false), 0, 100*time.Second)
	})
	t.Run("the caller's deadline", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.25, 1))
		assertRefusedAtOnce(t, gw, upstreamCallFor(gw, adapter, false), 50*time.Millisecond, 4*time.Second)
	})
}

// assertRefusedAtOnce spends the burst, then checks the next call, made with a
// deadline of timeout (none when 0), is refused at once with retryAfter.
func assertRefusedAtOnce(t *testing.T, gw *Gateway, call UpstreamCall, timeout, retryAfter time.Duration) {
	t.Helper()
	noop := func(context.Context, *registry.Credential) (int, error) { return 0, nil }
	if _, err := CallUpstream(context.Background(), gw, call, noop); err != nil {
		t.Fatalf("first call uses the burst: %v", err)
	}
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	start := time.Now()
	called := false
	_, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (int, error) {
		called = true
		return 0, nil
	})
	elapsed := time.Since(start)
	var busy *ErrUpstreamBusy
	if !errors.As(err, &busy) || called {
		t.Fatalf("called = %v, err = %v; want ErrUpstreamBusy and no call", called, err)
	}
	if elapsed > 20*time.Millisecond {
		t.Fatalf("refused after %v, want at once", elapsed)
	}
	// The base turn, which the response spreads.
	if busy.RetryAfter <= retryAfter-time.Second || busy.RetryAfter > retryAfter || busy.Reason != RefusedRateLimit {
		t.Fatalf("RetryAfter = %s (%s), want the turn of %s", busy.RetryAfter, busy.Reason, retryAfter)
	}
}

// Refused calls take nothing, so the next call is admitted on the schedule the
// last admitted one set.
func TestCallUpstream_RefusedCallsTakeNoToken(t *testing.T) {
	// One token per 50 ms, and a bound of 20 ms.
	gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(20, 1), WithUpstreamMaxWait(20*time.Millisecond))
	call := upstreamCallFor(gw, adapter, false)
	noop := func(context.Context, *registry.Credential) (int, error) { return 0, nil }
	if _, err := CallUpstream(context.Background(), gw, call, noop); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if _, err := CallUpstream(context.Background(), gw, call, noop); !errors.As(err, new(*ErrUpstreamBusy)) {
			t.Fatalf("err = %v, want ErrUpstreamBusy while the next token is 50 ms away", err)
		}
	}
	time.Sleep(40 * time.Millisecond)
	// Had the refusals taken tokens, the next turn would be a second away.
	if _, err := CallUpstream(context.Background(), gw, call, noop); err != nil {
		t.Fatalf("the call after the refusals: %v", err)
	}
}

// Metadata reads and artifact fetches have budgets of their own: spending one
// leaves the other untouched.
func TestCallUpstream_MetadataAndArtifactBudgetsAreIndependent(t *testing.T) {
	noop := func(context.Context, *registry.Credential) (int, error) { return 0, nil }
	busy := func(err error) bool { return errors.As(err, new(*ErrUpstreamBusy)) }

	t.Run("same policy", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.001, 1), WithUpstreamMaxWait(50*time.Millisecond))
		artifact := upstreamCallFor(gw, adapter, false)
		metadata := artifact
		metadata.Kind = UpstreamMetadata

		if _, err := CallUpstream(context.Background(), gw, artifact, noop); err != nil {
			t.Fatalf("artifact burst: %v", err)
		}
		if _, err := CallUpstream(context.Background(), gw, artifact, noop); !busy(err) {
			t.Fatalf("second artifact err = %v, want ErrUpstreamBusy", err)
		}
		if _, err := CallUpstream(context.Background(), gw, metadata, noop); err != nil {
			t.Fatalf("metadata after the artifact budget is spent: %v", err)
		}
		if _, err := CallUpstream(context.Background(), gw, metadata, noop); !busy(err) {
			t.Fatalf("second metadata err = %v, want ErrUpstreamBusy", err)
		}
	})

	t.Run("metadata set apart, before the artifact limit", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t, WithUpstreamMetadataRateLimit(0, 0), WithUpstreamRateLimit(0.001, 1), WithUpstreamMaxWait(50*time.Millisecond))
		artifact := upstreamCallFor(gw, adapter, false)
		metadata := artifact
		metadata.Kind = UpstreamMetadata

		for i := range 20 {
			if _, err := CallUpstream(context.Background(), gw, metadata, noop); err != nil {
				t.Fatalf("metadata call %d with its budget disabled: %v", i, err)
			}
		}
		if _, err := CallUpstream(context.Background(), gw, artifact, noop); err != nil {
			t.Fatalf("artifact burst: %v", err)
		}
		if _, err := CallUpstream(context.Background(), gw, artifact, noop); !busy(err) {
			t.Fatalf("second artifact err = %v, want ErrUpstreamBusy", err)
		}
	})
}

// A revalidation the limiter refuses is answered from the cached copy at once,
// not after the bound.
func TestFetchMetadataLive_RefusedRevalidationServesStaleAtOnce(t *testing.T) {
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0.001, 1))
	ad := &outageAdapter{fakeAdapter: fakeAdapter{name: "pypi"}, next: status(http.StatusOK)}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests"}
	p := auth.Principal{TenantID: "t1"}
	if _, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad); err != nil {
		t.Fatalf("first fetch: %v", err)
	}

	start := time.Now()
	res, err := gw.FetchMetadataLiveStale(context.Background(), p, art, ad)
	if err != nil {
		t.Fatalf("revalidation past the rate limit: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("stale copy served after %v, want at once", elapsed)
	}
	if !res.Stale || string(res.Body) != "good" {
		t.Fatalf("got stale=%v %q, want the cached copy marked stale", res.Stale, res.Body)
	}
	if ad.calls != 1 {
		t.Fatalf("upstream calls = %d, want 1", ad.calls)
	}
}
