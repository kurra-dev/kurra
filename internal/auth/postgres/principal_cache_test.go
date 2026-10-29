package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// fakeClock is a settable clock for the cache.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newTestCache() (*principalCache, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
	c := newPrincipalCache()
	c.now = clock.Now
	return c, clock
}

// countingFill returns a fill that counts its calls and verifies tenantID.
func countingFill(calls *atomic.Int64, tenantID string, expiresAt *time.Time) func(context.Context) (auth.Principal, *time.Time, error) {
	return func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		return auth.Principal{TenantID: tenantID, TokenPermissions: map[string]struct{}{string(rbac.PermissionNPMPull): {}}}, expiresAt, nil
	}
}

func TestPrincipalCache_HitMissAndTTL(t *testing.T) {
	c, clock := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	fill := countingFill(&calls, "t1", nil)

	for range 3 {
		if p, err := c.get(ctx, "k", fill); err != nil || p.TenantID != "t1" {
			t.Fatalf("get = %+v, %v", p, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fills = %d, want 1 (repeats are hits)", calls.Load())
	}

	clock.Advance(principalCacheTTL - time.Millisecond)
	_, _ = c.get(ctx, "k", fill)
	if calls.Load() != 1 {
		t.Fatalf("fills = %d just inside the TTL, want 1", calls.Load())
	}
	clock.Advance(time.Millisecond)
	_, _ = c.get(ctx, "k", fill)
	if calls.Load() != 2 {
		t.Fatalf("fills = %d at the TTL, want 2", calls.Load())
	}

	_, _ = c.get(ctx, "other", fill)
	if calls.Load() != 3 {
		t.Fatalf("fills = %d for another key, want 3", calls.Load())
	}
}

// A cached token stops at its own expiry, not at the end of the TTL.
func TestPrincipalCache_TokenExpiryOnHit(t *testing.T) {
	c, clock := newTestCache()
	ctx := context.Background()
	expires := clock.Now().Add(2 * time.Second)
	var calls atomic.Int64
	refused := false
	fill := func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		if refused {
			return auth.Principal{}, nil, auth.ErrInvalidToken
		}
		return auth.Principal{TenantID: "t1"}, &expires, nil
	}

	if _, err := c.get(ctx, "k", fill); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	if _, err := c.get(ctx, "k", fill); err != nil || calls.Load() != 1 {
		t.Fatalf("before expiry: err %v, fills %d, want a hit", err, calls.Load())
	}
	refused = true
	clock.Advance(time.Second)
	if _, err := c.get(ctx, "k", fill); !errors.Is(err, auth.ErrInvalidToken) || calls.Load() != 2 {
		t.Fatalf("at expiry: err %v, fills %d, want the database asked and a refusal", err, calls.Load())
	}
}

// Failures are never cached.
func TestPrincipalCache_FailuresAreNotCached(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	fail := func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		return auth.Principal{}, nil, auth.ErrInvalidToken
	}
	for range 3 {
		if _, err := c.get(ctx, "k", fail); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("err = %v", err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("fills = %d, want 3: a refusal must be looked up every time", calls.Load())
	}
	var ok atomic.Int64
	if _, err := c.get(ctx, "k", countingFill(&ok, "t1", nil)); err != nil || ok.Load() != 1 {
		t.Fatalf("a token that starts verifying is served at once: err %v, fills %d", err, ok.Load())
	}
}

func TestPrincipalCache_InvalidateDropsEverything(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	fill := countingFill(&calls, "t1", nil)
	_, _ = c.get(ctx, "a", fill)
	_, _ = c.get(ctx, "b", fill)
	c.invalidate()
	_, _ = c.get(ctx, "a", fill)
	_, _ = c.get(ctx, "b", fill)
	if calls.Load() != 4 {
		t.Fatalf("fills = %d, want 4 (both refilled after the invalidation)", calls.Load())
	}
}

// A fill that read the database before an invalidation must not be served
// after it, and a caller that arrives after the invalidation must not share
// that fill's answer.
func TestPrincipalCache_FillRacingInvalidation(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	release := make(chan struct{})
	started := make(chan struct{})
	staleFill := func(context.Context) (auth.Principal, *time.Time, error) {
		close(started)
		<-release
		return auth.Principal{TenantID: "stale"}, nil, nil
	}

	done := make(chan auth.Principal)
	go func() {
		p, _ := c.get(ctx, "k", staleFill)
		done <- p
	}()
	<-started
	c.invalidate()

	// A caller after the invalidation does not join the stale fill.
	var fresh atomic.Int64
	p, err := c.get(ctx, "k", countingFill(&fresh, "fresh", nil))
	if err != nil || p.TenantID != "fresh" || fresh.Load() != 1 {
		t.Fatalf("after invalidation: %+v, %v, fresh fills %d", p, err, fresh.Load())
	}

	close(release)
	if p := <-done; p.TenantID != "stale" {
		t.Fatalf("the racing caller got %+v", p)
	}
	// Nor does the stale fill replace the fresh entry once it finishes.
	p, _ = c.get(ctx, "k", countingFill(&fresh, "fresh", nil))
	if p.TenantID != "fresh" || fresh.Load() != 1 {
		t.Fatalf("served %+v (fresh fills %d) after the stale fill finished", p, fresh.Load())
	}
}

// A fill that finishes after an invalidation stores nothing a later call
// can see.
func TestPrincipalCache_StaleFillIsNotStored(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	fill := func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		if calls.Load() == 1 {
			c.invalidate() // a write lands while the first fill reads
			return auth.Principal{TenantID: "stale"}, nil, nil
		}
		return auth.Principal{TenantID: "fresh"}, nil, nil
	}
	_, _ = c.get(ctx, "k", fill)
	if p, _ := c.get(ctx, "k", fill); p.TenantID != "fresh" || calls.Load() != 2 {
		t.Fatalf("got %+v after %d fills, want a refill", p, calls.Load())
	}
}

// Concurrent misses for one key share one fill; distinct keys do not.
func TestPrincipalCache_ConcurrentMissesShareAFill(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	gate := make(chan struct{})
	fill := func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		<-gate
		return auth.Principal{TenantID: "t1"}, nil, nil
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if p, err := c.get(ctx, "k", fill); err != nil || p.TenantID != "t1" {
				t.Errorf("get = %+v, %v", p, err)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fills = %d, want 1", calls.Load())
	}

	var many atomic.Int64
	for i := range 64 {
		wg.Go(func() {
			for range 50 {
				if _, err := c.get(ctx, fmt.Sprint("key-", i), countingFill(&many, "t1", nil)); err != nil {
					t.Error(err)
				}
				if i%16 == 0 {
					c.invalidate()
				}
			}
		})
	}
	wg.Wait()
}

// A caller whose context ends stops waiting for a shared fill.
func TestPrincipalCache_CallerCancellation(t *testing.T) {
	c, _ := newTestCache()
	gate := make(chan struct{})
	defer close(gate)
	fill := func(context.Context) (auth.Principal, *time.Time, error) {
		<-gate
		return auth.Principal{}, nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.get(ctx, "k", fill); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// What a caller does to its principal's maps never reaches another caller.
func TestPrincipalCache_PrincipalsAreCopies(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var calls atomic.Int64
	fill := func(context.Context) (auth.Principal, *time.Time, error) {
		calls.Add(1)
		return auth.Principal{
			TokenPermissions: map[string]struct{}{string(rbac.PermissionNPMPull): {}},
			RegistryIDs:      map[string]struct{}{"r1": {}},
		}, nil, nil
	}
	p, _ := c.get(ctx, "k", fill)
	p.TokenPermissions["org:admin"] = struct{}{}
	p.RegistryIDs["r2"] = struct{}{}
	again, _ := c.get(ctx, "k", fill)
	if len(again.TokenPermissions) != 1 || len(again.RegistryIDs) != 1 || calls.Load() != 1 {
		t.Fatalf("cached principal changed through a caller's copy: %+v", again)
	}
}

func TestPrincipalCache_BoundedAndSwept(t *testing.T) {
	c, clock := newTestCache()
	c.perShardMax = 1
	ctx := context.Background()
	var calls atomic.Int64
	for i := range 1000 {
		_, _ = c.get(ctx, fmt.Sprint("k", i), countingFill(&calls, "t1", nil))
	}
	if n := c.entries.Len(); n > 64 {
		t.Fatalf("entries = %d, want at most one per shard", n)
	}
	clock.Advance(principalCacheSweepInterval + principalCacheTTL)
	c.invalidate()
	c.sweepIfDue(clock.Now())
	deadline := time.Now().Add(2 * time.Second)
	for c.entries.Len() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := c.entries.Len(); n != 0 {
		t.Fatalf("entries after sweep = %d, want 0", n)
	}
}

// changed tells the other instances, coalescing a burst, and always once
// more after the last change.
func TestPrincipalCache_ChangedNotifies(t *testing.T) {
	c, _ := newTestCache()
	var notified atomic.Int64
	fn := func() { notified.Add(1) }
	c.notify.Store(&fn)
	before := c.epoch.Load()
	for range 100 {
		c.changed()
	}
	if c.epoch.Load() != before+100 {
		t.Fatalf("epoch moved %d, want 100", c.epoch.Load()-before)
	}
	deadline := time.Now().Add(2 * time.Second)
	for (notified.Load() == 0 || c.notifyPending.Load()) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := notified.Load(); n < 1 || n > 100 {
		t.Fatalf("notified %d times", n)
	}
	c.invalidate() // a change from another instance is not echoed
	time.Sleep(10 * time.Millisecond)
	if c.notifyPending.Load() {
		t.Fatal("invalidate started a notification")
	}
}
