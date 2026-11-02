package cache

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// countingLimiter is a TokenBucket that records the key of every Wait and
// Allow.
type countingLimiter struct {
	*ratelimit.TokenBucket
	mu   sync.Mutex
	keys []string
}

func (c *countingLimiter) Wait(ctx context.Context, key string, rate, burst float64) error {
	c.record(key)
	return c.TokenBucket.Wait(ctx, key, rate, burst)
}

func (c *countingLimiter) Allow(key string, rate, burst float64) (bool, time.Duration, int) {
	c.record(key)
	return c.TokenBucket.Allow(key, rate, burst)
}

func (c *countingLimiter) record(key string) {
	c.mu.Lock()
	c.keys = append(c.keys, key)
	c.mu.Unlock()
}

func (c *countingLimiter) called() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.keys...)
}

// limitedCredentials is a credential store, safe for concurrent use, whose
// credentials' limits a test can change between calls.
type limitedCredentials struct {
	mu    sync.Mutex
	creds map[string]upstreamcred.Resolved
}

func (s *limitedCredentials) set(id string, limit *upstreamcred.RateLimit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creds[id] = upstreamcred.Resolved{
		Credential: upstreamcred.Credential{ID: id, TenantID: "t1", Scheme: "bearer", UpstreamRateLimit: limit},
		Secret:     "s",
	}
}

func (s *limitedCredentials) Resolve(_ context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.creds[id]
	if !ok || c.TenantID != tenantID {
		return upstreamcred.Resolved{}, upstreamcred.ErrNotFound
	}
	return c, nil
}

// credentialCallGateway is a gateway whose mirrors share one upstream host.
func credentialCallGateway(t *testing.T, opts ...Option) (*Gateway, registry.Adapter, *limitedCredentials) {
	t.Helper()
	gw, adapter := upstreamCallGateway(t, append([]Option{WithUpstreamMaxWait(20 * time.Millisecond)}, opts...)...)
	creds := &limitedCredentials{creds: map[string]upstreamcred.Resolved{}}
	gw.UpstreamCredentials = creds
	return gw, adapter, creds
}

// mirrorCall is a call made for mirror registryID with credentialID, none for
// an anonymous mirror.
func mirrorCall(adapter registry.Adapter, registryID, credentialID string) UpstreamCall {
	call := upstreamCallFor(nil, adapter, false)
	call.Artifact.RegistryID = registryID
	call.Artifact.UpstreamCredentialID = credentialID
	return call
}

func rateLimit(rate float64, burst int) *upstreamcred.RateLimit {
	return &upstreamcred.RateLimit{RequestsPerSecond: rate, Burst: burst}
}

// admitted makes n calls one after another and counts those the limiter let
// through.
func admitted(t *testing.T, gw *Gateway, call UpstreamCall, n int) int {
	t.Helper()
	ok := 0
	for range n {
		_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) { return 0, nil })
		switch {
		case err == nil:
			ok++
		case !errors.As(err, new(*ErrUpstreamBusy)):
			t.Fatalf("call: %v", err)
		}
	}
	return ok
}

// Every mirror that uses a credential draws on its one limit.
func TestUpstreamLimiter_MirrorsSharingACredentialShareItsLimit(t *testing.T) {
	gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
	creds.set("c1", rateLimit(0.001, 3))

	if got := admitted(t, gw, mirrorCall(adapter, "r1", "c1"), 2); got != 2 {
		t.Fatalf("r1 admitted %d of 2", got)
	}
	if got := admitted(t, gw, mirrorCall(adapter, "r2", "c1"), 5); got != 1 {
		t.Fatalf("r2 admitted %d of 5 after r1 spent 2 of the credential's 3, want 1", got)
	}
}

// Mirrors of one host with different credentials have separate limits.
func TestUpstreamLimiter_CredentialsOfOneHostHaveTheirOwnLimits(t *testing.T) {
	gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
	creds.set("c1", rateLimit(0.001, 2))
	creds.set("c2", rateLimit(0.001, 2))

	if got := admitted(t, gw, mirrorCall(adapter, "r1", "c1"), 5); got != 2 {
		t.Fatalf("c1 admitted %d of 5, want its burst of 2", got)
	}
	if got := admitted(t, gw, mirrorCall(adapter, "r2", "c2"), 5); got != 2 {
		t.Fatalf("c2 admitted %d of 5 after c1 spent its own, want its burst of 2", got)
	}
}

func TestUpstreamLimiter_CredentialLimitOnlyLowers(t *testing.T) {
	t.Run("below the operator's caps the credential", func(t *testing.T) {
		gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
		creds.set("c1", rateLimit(0.001, 3))
		if got := admitted(t, gw, mirrorCall(adapter, "r1", "c1"), 10); got != 3 {
			t.Fatalf("admitted %d of 10, want the credential's burst of 3", got)
		}
	})
	t.Run("above the operator's raises nothing", func(t *testing.T) {
		gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(0.001, 2))
		creds.set("c1", rateLimit(1000, 1000))
		if got := admitted(t, gw, mirrorCall(adapter, "r1", "c1"), 10); got != 2 {
			t.Fatalf("admitted %d of 10, want the operator's burst of 2", got)
		}
	})
	t.Run("with the operator's limits off", func(t *testing.T) {
		gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(0, 0))
		creds.set("c1", rateLimit(0.001, 1))
		if got := admitted(t, gw, mirrorCall(adapter, "r1", "c1"), 5); got != 1 {
			t.Fatalf("admitted %d of 5, want the credential's burst of 1", got)
		}
	})
	t.Run("an anonymous mirror has no limit of its own", func(t *testing.T) {
		gw, adapter, _ := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
		if got := admitted(t, gw, mirrorCall(adapter, "r1", ""), 20); got != 20 {
			t.Fatalf("admitted %d of 20, want all", got)
		}
	})
}

// Metadata reads and artifact fetches each have their own operator budget,
// but a credential's limit counts them together.
func TestUpstreamLimiter_CredentialLimitCountsMetadataAndArtifacts(t *testing.T) {
	gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
	creds.set("c1", rateLimit(0.001, 1))
	artifact := mirrorCall(adapter, "r1", "c1")
	metadata := artifact
	metadata.Kind = UpstreamMetadata
	if got := admitted(t, gw, artifact, 1); got != 1 {
		t.Fatal("the artifact fetch was refused")
	}
	if got := admitted(t, gw, metadata, 1); got != 0 {
		t.Fatal("the metadata read passed the credential's spent limit")
	}
}

// A change to a credential's limit applies from the next call: the limit is
// read with the credential, which every credentialed call resolves.
func TestUpstreamLimiter_ACredentialEditAppliesToTheNextCall(t *testing.T) {
	gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
	call := mirrorCall(adapter, "r1", "c1")
	creds.set("c1", nil)
	if got := admitted(t, gw, call, 5); got != 5 {
		t.Fatalf("admitted %d of 5 without a limit", got)
	}
	creds.set("c1", rateLimit(0.001, 1))
	if got := admitted(t, gw, call, 5); got != 1 {
		t.Fatalf("admitted %d of 5 once limited, want 1", got)
	}
	creds.set("c1", nil)
	if got := admitted(t, gw, call, 5); got != 5 {
		t.Fatalf("admitted %d of 5 after the limit was removed", got)
	}
}

// Many callers at once through mirrors sharing a credential get exactly its
// burst.
func TestUpstreamLimiter_CredentialLimitHoldsUnderConcurrency(t *testing.T) {
	gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimit(1000, 1000))
	creds.set("c1", rateLimit(0.001, 5))
	var ok atomic.Int64
	var wg sync.WaitGroup
	for i := range 64 {
		call := mirrorCall(adapter, "r"+strconv.Itoa(i%4), "c1")
		wg.Go(func() {
			_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) { return 0, nil })
			if err == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if got := ok.Load(); got != 5 {
		t.Fatalf("admitted %d of 64, want the credential's burst of 5", got)
	}
}

// A credential without a limit of its own costs the backend nothing more: the
// tenant bucket and the ceiling, as before. One that cannot be resolved spends
// no token at all.
func TestUpstreamLimiter_NoCredentialLimitNoExtraBackendCall(t *testing.T) {
	for _, tc := range []struct {
		name, credential string
		limit            *upstreamcred.RateLimit
		want             []string
	}{
		{"anonymous", "", nil, []string{"tenant:t1:registry.example", "registry.example"}},
		{"no limit", "c1", nil, []string{"tenant:t1:registry.example#c1", "registry.example#c1"}},
		{"a limit", "c1", rateLimit(10, 10), []string{"credential:c1", "tenant:t1:registry.example#c1", "registry.example#c1"}},
		{"unresolvable", "gone", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &countingLimiter{TokenBucket: ratelimit.NewTokenBucket()}
			gw, adapter, creds := credentialCallGateway(t, WithUpstreamRateLimitBackend(backend, 1000, 1000))
			if tc.credential == "c1" {
				creds.set("c1", tc.limit)
			}
			_, err := CallUpstream(context.Background(), gw, mirrorCall(adapter, "r1", tc.credential),
				func(context.Context, *registry.Credential) (int, error) { return 0, nil })
			if (err != nil) != (tc.credential == "gone") {
				t.Fatalf("err = %v", err)
			}
			if got := backend.called(); strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("backend calls = %v, want %v", got, tc.want)
			}
		})
	}
}

// When a later bucket refuses, every earlier one gets its token back, once.
func TestUpstreamLimiter_ALaterRefusalGivesEarlierTokensBack(t *testing.T) {
	const rate, burst = 1, 3
	own := credentialBudget{id: "c1", limit: upstreamBudget{rate, burst}}
	const ownKey, tenantKey = "credential:c1", "tenant:t1:up"

	// left checks key has exactly n tokens.
	left := func(t *testing.T, tb *ratelimit.TokenBucket, key string, n int) {
		t.Helper()
		for i := range n {
			if ok, _, _ := tb.Allow(key, rate, burst); !ok {
				t.Fatalf("%s: token %d of %d is gone: the refused call kept it", key, i+1, n)
			}
		}
		if ok, _, _ := tb.Allow(key, rate, burst); ok {
			t.Fatalf("%s has more than %d tokens: one was given back twice", key, n)
		}
	}
	take := func(t *testing.T, tb *ratelimit.TokenBucket, key string, n int) {
		t.Helper()
		for range n {
			if ok, _, _ := tb.Allow(key, rate, burst); !ok {
				t.Fatalf("%s: a fresh bucket refused", key)
			}
		}
	}

	t.Run("the ceiling", func(t *testing.T) {
		l := newUpstreamLimiter(rate, burst)
		tb := l.backend.(*ratelimit.TokenBucket)
		for i := range burst * globalCeilingFactor {
			if err := l.Wait(context.Background(), UpstreamArtifact, "other-"+strconv.Itoa(i), "up", "up", credentialBudget{}); err != nil {
				t.Fatal(err)
			}
		}
		take(t, tb, ownKey, 1)
		take(t, tb, tenantKey, 1)

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := l.Wait(ctx, UpstreamArtifact, "t1", "up", "up", own); err == nil {
			t.Fatal("the spent ceiling admitted t1")
		}
		left(t, tb, tenantKey, 2)
		left(t, tb, ownKey, 2)
	})
	t.Run("the tenant", func(t *testing.T) {
		l := newUpstreamLimiter(rate, burst)
		tb := l.backend.(*ratelimit.TokenBucket)
		take(t, tb, tenantKey, burst)
		take(t, tb, ownKey, 1)

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := l.Wait(ctx, UpstreamArtifact, "t1", "up", "up", own); err == nil {
			t.Fatal("the spent tenant bucket admitted t1")
		}
		left(t, tb, ownKey, 2)
	})
}
