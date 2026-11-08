package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// countingBlocklistChecker counts calls and returns a fixed verdict (or
// error) — a stand-in for a real Postgres-backed BlocklistChecker, same
// role fakeAdapter plays for registry.Adapter elsewhere in this package.
type countingBlocklistChecker struct {
	calls   atomic.Int32
	verdict policy.Verdict
	err     error

	release chan struct{} // if non-nil, Check blocks on this before returning — see the coalescing test
}

func (c *countingBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	c.calls.Add(1)
	if c.release != nil {
		<-c.release
	}
	return c.verdict, c.err
}

func TestCachedBlocklistChecker_CachesWithinTTL(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	for range 5 {
		verdict, err := c.Check(context.Background(), principal, art)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if verdict.Decision != policy.Allow {
			t.Fatalf("Decision = %v, want Allow", verdict.Decision)
		}
	}
	if got := inner.calls.Load(); got != 1 {
		t.Fatalf("inner.Check called %d times, want 1", got)
	}
}

func TestCachedBlocklistChecker_DifferentKeysDontShareEntries(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}

	// Two different npm versions of the same package: art.Version is
	// empty for npm on the wire, so this only stays distinct if the
	// cache key also folds in Path (via art.CacheKey()) — see
	// blocklistCacheKey's doc.
	artV1 := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	artV2 := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-2.0.0.tgz"}

	if _, err := c.Check(context.Background(), principal, artV1); err != nil {
		t.Fatalf("Check v1: %v", err)
	}
	if _, err := c.Check(context.Background(), principal, artV2); err != nil {
		t.Fatalf("Check v2: %v", err)
	}
	if got := inner.calls.Load(); got != 2 {
		t.Fatalf("inner.Check called %d times, want 2 (v1 and v2 must not collide)", got)
	}
}

func TestCachedBlocklistChecker_DifferentTenantsDontShareEntries(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	if _, err := c.Check(context.Background(), auth.Principal{TenantID: "t1"}, art); err != nil {
		t.Fatalf("Check t1: %v", err)
	}
	if _, err := c.Check(context.Background(), auth.Principal{TenantID: "t2"}, art); err != nil {
		t.Fatalf("Check t2: %v", err)
	}
	if got := inner.calls.Load(); got != 2 {
		t.Fatalf("inner.Check called %d times, want 2 (t1 and t2 must not collide)", got)
	}
}

func TestCachedBlocklistChecker_ErrorsAreNeverCached(t *testing.T) {
	inner := &countingBlocklistChecker{err: errBoom}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	for range 3 {
		if _, err := c.Check(context.Background(), principal, art); err != errBoom {
			t.Fatalf("Check: got err %v, want errBoom", err)
		}
	}
	if got := inner.calls.Load(); got != 3 {
		t.Fatalf("inner.Check called %d times, want 3 (an error must never be cached)", got)
	}
}

func TestCachedBlocklistChecker_RefreshesAfterTTL(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	if _, err := c.Check(context.Background(), principal, art); err != nil {
		t.Fatalf("Check: %v", err)
	}

	// Force the cached entry to already be expired, rather than sleeping
	// out the real 30s TTL.
	key := blocklistCacheKey(principal.TenantID, art)
	c.entries.Update(key, func(e blocklistCacheEntry, _ bool) (blocklistCacheEntry, bool) {
		e.expiresAt = time.Now().Add(-time.Second)
		return e, true
	})

	if _, err := c.Check(context.Background(), principal, art); err != nil {
		t.Fatalf("Check after expiry: %v", err)
	}
	if got := inner.calls.Load(); got != 2 {
		t.Fatalf("inner.Check called %d times, want 2 (expired entry must be refreshed)", got)
	}
}

func TestCachedBlocklistChecker_Invalidate(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	if _, err := c.Check(context.Background(), principal, art); err != nil {
		t.Fatalf("Check: %v", err)
	}

	c.Invalidate("t1", "npm", "left-pad")

	if _, err := c.Check(context.Background(), principal, art); err != nil {
		t.Fatalf("Check after Invalidate: %v", err)
	}
	if got := inner.calls.Load(); got != 2 {
		t.Fatalf("inner.Check called %d times, want 2 (Invalidate must force a refresh)", got)
	}
}

// An override of a hosted package is written under the ecosystem's hosted
// name, so its invalidation drops the hosted verdict and not the mirrors'.
func TestCachedBlocklistChecker_InvalidateHostedApart(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	hosted := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Hosted: true}
	mirrored := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0"}
	for _, art := range []registry.Artifact{hosted, mirrored} {
		if _, err := c.Check(context.Background(), principal, art); err != nil {
			t.Fatal(err)
		}
	}

	c.Invalidate("t1", "npm-published", "left-pad")
	for _, art := range []registry.Artifact{hosted, mirrored} {
		if _, err := c.Check(context.Background(), principal, art); err != nil {
			t.Fatal(err)
		}
	}
	if got := inner.calls.Load(); got != 3 {
		t.Fatalf("inner.Check called %d times, want 3 (only the hosted verdict refreshed)", got)
	}
}

// A Go module's override applies to its escaped and real spellings and a
// block to every letter case, so an invalidation reaches all of them.
func TestCachedBlocklistChecker_InvalidateGoSpellings(t *testing.T) {
	for _, tc := range []struct{ cached, invalidated string }{
		{"github.com/Azure/x", "github.com/Azure/x"},
		{"github.com/Azure/x", "github.com/!azure/x"},
		{"github.com/!azure/x", "github.com/Azure/x"},
		{"github.com/azure/x", "github.com/Azure/x"},
	} {
		inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		c := NewCachedBlocklistChecker(inner)
		principal := auth.Principal{TenantID: "t1"}
		art := registry.Artifact{Ecosystem: "go", Name: tc.cached, Version: "v1.0.0", Path: "zip"}
		if _, err := c.Check(context.Background(), principal, art); err != nil {
			t.Fatal(err)
		}
		c.Invalidate("t1", "go", tc.invalidated)
		if _, err := c.Check(context.Background(), principal, art); err != nil {
			t.Fatal(err)
		}
		if got := inner.calls.Load(); got != 2 {
			t.Errorf("cached %q, invalidated %q: inner.Check called %d times, want 2", tc.cached, tc.invalidated, got)
		}
	}
	// Other ecosystems stay exact.
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "Left-Pad", Path: "left-pad-1.0.0.tgz"}
	_, _ = c.Check(context.Background(), principal, art)
	c.Invalidate("t1", "npm", "left-pad")
	_, _ = c.Check(context.Background(), principal, art)
	if got := inner.calls.Load(); got != 1 {
		t.Errorf("npm invalidation matched another case: inner.Check called %d times, want 1", got)
	}
}

func TestCachedBlocklistChecker_InvalidateLeavesOtherEntriesAlone(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	leftPad := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	isEven := registry.Artifact{Ecosystem: "npm", Name: "is-even", Path: "is-even-1.0.0.tgz"}

	if _, err := c.Check(context.Background(), principal, leftPad); err != nil {
		t.Fatalf("Check left-pad: %v", err)
	}
	if _, err := c.Check(context.Background(), principal, isEven); err != nil {
		t.Fatalf("Check is-even: %v", err)
	}

	// Clearing left-pad's override must not force is-even to refresh too.
	c.Invalidate("t1", "npm", "left-pad")

	if _, err := c.Check(context.Background(), principal, leftPad); err != nil {
		t.Fatalf("Check left-pad after Invalidate: %v", err)
	}
	if _, err := c.Check(context.Background(), principal, isEven); err != nil {
		t.Fatalf("Check is-even after Invalidate: %v", err)
	}
	if got := inner.calls.Load(); got != 3 {
		t.Fatalf("inner.Check called %d times, want 3 (left-pad, is-even, left-pad again — is-even must stay cached)", got)
	}
}

func TestCachedBlocklistChecker_CoalescesConcurrentMisses(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}, release: make(chan struct{})}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	const callers = 20
	var wg sync.WaitGroup
	wg.Add(callers)
	errs := make([]error, callers)
	for i := range callers {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.Check(context.Background(), principal, art)
		}(i)
	}

	time.Sleep(50 * time.Millisecond) // let every goroutine reach Check and queue behind the singleflight leader
	close(inner.release)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: unexpected error: %v", i, err)
		}
	}
	if got := inner.calls.Load(); got != 1 {
		t.Fatalf("inner.Check called %d times, want 1 (concurrent misses for the same key must coalesce)", got)
	}
}

// primeExpired caches verdict for art, then ages the entry to expired ago and
// makes the wrapped checker fail.
func primeExpired(t *testing.T, verdict policy.Verdict, expired time.Duration) (*CachedBlocklistChecker, *countingBlocklistChecker, auth.Principal, registry.Artifact) {
	t.Helper()
	inner := &countingBlocklistChecker{verdict: verdict}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	if _, err := c.Check(context.Background(), principal, art); err != nil {
		t.Fatalf("priming check: %v", err)
	}
	c.entries.Update(blocklistCacheKey(principal.TenantID, art), func(e blocklistCacheEntry, _ bool) (blocklistCacheEntry, bool) {
		e.expiresAt = time.Now().Add(-expired)
		return e, true
	})
	inner.err = errBoom
	return c, inner, principal, art
}

// A failing lookup keeps enforcing a block, but an earlier allow or warn is
// not an answer: the caller sees the error and applies the tenant's posture.
func TestCachedBlocklistChecker_OnlyABlockStandsInForAFailedLookup(t *testing.T) {
	t.Run("block is kept", func(t *testing.T) {
		c, _, principal, art := primeExpired(t, policy.Verdict{Decision: policy.Block, Reasons: []string{"known malicious"}}, time.Minute)
		v, err := c.Check(context.Background(), principal, art)
		if err != nil || v.Decision != policy.Block {
			t.Fatalf("verdict = %+v, err = %v; want the last block", v, err)
		}
	})
	for _, d := range []policy.Decision{policy.Allow, policy.Warn} {
		t.Run(d.String()+" is not used", func(t *testing.T) {
			c, _, principal, art := primeExpired(t, policy.Verdict{Decision: d}, time.Minute)
			if v, err := c.Check(context.Background(), principal, art); err != errBoom {
				t.Fatalf("verdict = %+v, err = %v; want errBoom", v, err)
			}
		})
	}
	t.Run("block older than the retention is not used", func(t *testing.T) {
		c, _, principal, art := primeExpired(t, policy.Verdict{Decision: policy.Block}, blocklistStaleBlockTTL+time.Minute)
		if _, err := c.Check(context.Background(), principal, art); err != errBoom {
			t.Fatalf("err = %v, want errBoom", err)
		}
	})
	t.Run("block just inside the retention is kept", func(t *testing.T) {
		c, _, principal, art := primeExpired(t, policy.Verdict{Decision: policy.Block}, blocklistStaleBlockTTL-time.Minute)
		if v, err := c.Check(context.Background(), principal, art); err != nil || v.Decision != policy.Block {
			t.Fatalf("verdict = %+v, err = %v; want the block", v, err)
		}
	})
	t.Run("an invalidated block is not resurrected", func(t *testing.T) {
		c, _, principal, art := primeExpired(t, policy.Verdict{Decision: policy.Block}, time.Minute)
		c.Invalidate(principal.TenantID, art.Ecosystem, art.Name)
		if _, err := c.Check(context.Background(), principal, art); err != errBoom {
			t.Fatalf("err = %v, want errBoom", err)
		}
	})
}

// Callers coalesced behind a failing lookup all get the error.
func TestCachedBlocklistChecker_CoalescedCallersAllGetTheError(t *testing.T) {
	inner := &countingBlocklistChecker{err: errBoom, release: make(chan struct{})}
	c := NewCachedBlocklistChecker(inner)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	const callers = 10
	var wg sync.WaitGroup
	wg.Add(callers)
	verdicts := make([]policy.Verdict, callers)
	errs := make([]error, callers)
	for i := range callers {
		go func(i int) {
			defer wg.Done()
			verdicts[i], errs[i] = c.Check(context.Background(), principal, art)
		}(i)
	}
	time.Sleep(50 * time.Millisecond)
	close(inner.release)
	wg.Wait()

	for i := range callers {
		if errs[i] != errBoom || verdicts[i].Decision != policy.Allow || verdicts[i].Source != "" {
			t.Fatalf("caller %d: verdict = %+v, err = %v; want errBoom and no verdict", i, verdicts[i], errs[i])
		}
	}
}
