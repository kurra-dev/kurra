package cache

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func upstreamCallGateway(t *testing.T, opts ...Option) (*Gateway, registry.Adapter) {
	t.Helper()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry.example",
	}
	gw := robustnessGateway(t, memstore.New(), adapter)
	for _, opt := range opts {
		opt(gw)
	}
	return gw, adapter
}

func upstreamCallFor(gw *Gateway, adapter registry.Adapter, throttled bool) UpstreamCall {
	return UpstreamCall{
		Principal: auth.Principal{TenantID: "t1"},
		Artifact:  registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest"},
		Adapter:   adapter,
		Throttled: throttled,
	}
}

func throttled429(art registry.Artifact) error {
	return &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusTooManyRequests, RetryAfter: time.Minute}
}

// The one function every upstream request goes through must not make the
// request when any of its protections says no.
func TestCallUpstream_DoesNotCallWhenAProtectionRefuses(t *testing.T) {
	t.Run("backoff window is open", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t)
		call := upstreamCallFor(gw, adapter, true)
		gw.observeUpstream(call.Principal.TenantID, call.Artifact, adapter, throttled429(call.Artifact))

		called := false
		_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) {
			called = true
			return 0, nil
		})
		if !errors.As(err, new(*ErrUpstreamBackoff)) || called {
			t.Fatalf("called = %v, err = %v; want ErrUpstreamBackoff and no call", called, err)
		}
	})

	t.Run("quota is exhausted", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t)
		quota := newMemQuota()
		gw.Quota = quota
		call := upstreamCallFor(gw, adapter, true)
		quota.set(quotaKey("t1", "registry.example"), UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

		called := false
		_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) {
			called = true
			return 0, nil
		})
		if !errors.As(err, new(*ErrUpstreamQuotaExhausted)) || called {
			t.Fatalf("called = %v, err = %v; want ErrUpstreamQuotaExhausted and no call", called, err)
		}
	})

	t.Run("credential is configured but cannot be resolved", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t)
		call := upstreamCallFor(gw, adapter, false)
		call.Artifact.UpstreamCredentialID = "missing"

		called := false
		_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) {
			called = true
			return 0, nil
		})
		if !errors.Is(err, ErrCredentialUnavailable) || called {
			t.Fatalf("called = %v, err = %v; want ErrCredentialUnavailable and no call", called, err)
		}
	})

	t.Run("rate limit wait outlasts the context", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.001, 1))
		call := upstreamCallFor(gw, adapter, false)
		if _, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) { return 0, nil }); err != nil {
			t.Fatalf("first call uses the burst: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		called := false
		_, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (int, error) {
			called = true
			return 0, nil
		})
		if !errors.As(err, new(*ErrUpstreamBusy)) || called {
			t.Fatalf("called = %v, err = %v; want ErrUpstreamBusy and no call", called, err)
		}
	})
}

// A burst of cold artifacts must not queue behind the upstream's rate limit for
// minutes: past a bound the request is told to come back, with a Retry-After.
func TestCallUpstream_ABusyUpstreamIsReportedNotQueuedFor(t *testing.T) {
	gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.001, 1), WithUpstreamMaxWait(50*time.Millisecond))
	call := upstreamCallFor(gw, adapter, false)
	if _, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) { return 0, nil }); err != nil {
		t.Fatalf("first call uses the burst: %v", err)
	}

	start := time.Now()
	called := false
	_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) {
		called = true
		return 0, nil
	})
	var busy *ErrUpstreamBusy
	if !errors.As(err, &busy) || called {
		t.Fatalf("called = %v, err = %v; want ErrUpstreamBusy and no call", called, err)
	}
	if busy.RetryAfter <= 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("RetryAfter = %v after %v; want a retry hint, quickly", busy.RetryAfter, time.Since(start))
	}
}

// A request that is not Throttled ignores the window; one that is opens and
// closes it from the outcome.
func TestCallUpstream_BackoffWindowFollowsTheOutcome(t *testing.T) {
	gw, adapter := upstreamCallGateway(t)
	call := upstreamCallFor(gw, adapter, true)
	ctx := context.Background()
	ok := func(context.Context, *registry.Credential) (int, error) { return 1, nil }

	if _, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (int, error) {
		return 0, throttled429(call.Artifact)
	}); !errors.As(err, new(*registry.ErrUpstreamStatus)) {
		t.Fatalf("the upstream's error should pass through, got %v", err)
	}
	if _, err := CallUpstream(ctx, gw, call, ok); !errors.As(err, new(*ErrUpstreamBackoff)) {
		t.Fatalf("a 429 should open the window, got %v", err)
	}

	unthrottled := call
	unthrottled.Throttled = false
	if _, err := CallUpstream(ctx, gw, unthrottled, ok); err != nil {
		t.Fatalf("a call that is not Throttled ignores the window, got %v", err)
	}

	// The queue's own pause for the caller holds until its window ends, even
	// once the window before the slot has closed.
	gw.backoff.clear(gw.upstreamRateKey(call.Artifact, adapter))
	var paused *ErrUpstreamBackoff
	if _, err := CallUpstream(ctx, gw, call, ok); !errors.As(err, &paused) || paused.StatusCode != http.StatusTooManyRequests || paused.RetryAfter <= 0 {
		t.Fatalf("inside the queue's pause: %v, want the upstream's 429", err)
	}

	off, offAdapter := upstreamCallGateway(t)
	off.inflightCaps.fair = false
	if _, err := CallUpstream(ctx, off, upstreamCallFor(off, offAdapter, true), func(context.Context, *registry.Credential) (int, error) {
		return 0, throttled429(call.Artifact)
	}); err == nil {
		t.Fatal("want the upstream's 429")
	}
	off.backoff.clear(off.upstreamRateKey(call.Artifact, offAdapter))
	if _, err := CallUpstream(ctx, off, upstreamCallFor(off, offAdapter, true), ok); err != nil {
		t.Fatalf("after the window closes, with fair queuing off: %v", err)
	}
}

func TestCallUpstream_AnonymousSkipsTheCredential(t *testing.T) {
	gw, adapter := upstreamCallGateway(t)
	call := upstreamCallFor(gw, adapter, false)
	call.Artifact.UpstreamCredentialID = "missing"
	call.Anonymous = true

	if _, err := CallUpstream(context.Background(), gw, call, func(_ context.Context, cred *registry.Credential) (int, error) {
		if cred != nil {
			t.Fatal("got a credential")
		}
		return 0, nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The expected-digest lookup is an upstream read like any other, so it stays
// away while the upstream asked not to be called.
func TestWithExpectedDigest_HonoursTheBackoffWindow(t *testing.T) {
	adapter := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "x"}, metadata: sha256Hex("x")}
	gw, _ := digestGateway(t, adapter)
	gw.observeUpstream("t1", digestArt, adapter, throttled429(digestArt))

	_, err := gw.withExpectedDigest(context.Background(), auth.Principal{TenantID: "t1"}, digestArt, adapter)
	if !errors.As(err, new(*ErrUpstreamBackoff)) {
		t.Fatalf("err = %v, want ErrUpstreamBackoff", err)
	}
	if adapter.metaCalls != 0 {
		t.Fatalf("the upstream was contacted %d time(s) inside its backoff window", adapter.metaCalls)
	}
}
