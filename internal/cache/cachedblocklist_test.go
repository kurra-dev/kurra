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
