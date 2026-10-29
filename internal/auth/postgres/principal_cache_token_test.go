package postgres

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
)

// Invalidating one token leaves every other cached, under the same epoch.
func TestPrincipalCache_InvalidateTokenLeavesOthers(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	var a, b atomic.Int64
	_, _ = c.get(ctx, "a", countingFill(&a, "t1", nil))
	_, _ = c.get(ctx, "b", countingFill(&b, "t1", nil))
	epoch := c.epoch.Load()
	c.invalidateToken("a")
	_, _ = c.get(ctx, "a", countingFill(&a, "t1", nil))
	_, _ = c.get(ctx, "b", countingFill(&b, "t1", nil))
	if a.Load() != 2 || b.Load() != 1 || c.epoch.Load() != epoch {
		t.Fatalf("fills a=%d b=%d, epoch %d -> %d; want a refilled, b a hit, epoch kept", a.Load(), b.Load(), epoch, c.epoch.Load())
	}
}

// A fill of a token that read the database before that token was
// invalidated is neither stored nor shared with a caller arriving after.
func TestPrincipalCache_FillRacingTokenInvalidation(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.get(ctx, "k", func(context.Context) (auth.Principal, *time.Time, error) {
			close(started)
			<-release
			return auth.Principal{TenantID: "stale"}, nil, nil
		})
	}()
	<-started
	c.invalidateToken("k")

	revoked := func(context.Context) (auth.Principal, *time.Time, error) {
		return auth.Principal{}, nil, auth.ErrInvalidToken
	}
	if _, err := c.get(ctx, "k", revoked); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("a caller after the invalidation joined the stale fill: %v", err)
	}
	close(release)
	<-done
	if _, err := c.get(ctx, "k", revoked); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("the stale fill was stored: %v", err)
	}
}

// Under concurrent fills, a token revoked and then invalidated is refused by
// every verification that starts after.
func TestPrincipalCache_TokenInvalidationNeverResurrects(t *testing.T) {
	c, _ := newTestCache()
	ctx := context.Background()
	for round := range 200 {
		key := fmt.Sprint("k", round%4)
		var revoked atomic.Bool
		fill := func(context.Context) (auth.Principal, *time.Time, error) {
			live := !revoked.Load()
			runtime.Gosched() // widen the window between the read and the store
			if !live {
				return auth.Principal{}, nil, auth.ErrInvalidToken
			}
			return auth.Principal{TenantID: "t1"}, nil, nil
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						_, _ = c.get(ctx, key, fill)
					}
				}
			})
		}
		runtime.Gosched()
		revoked.Store(true)
		c.invalidateToken(key)
		for i := range 20 {
			if _, err := c.get(ctx, key, fill); !errors.Is(err, auth.ErrInvalidToken) {
				close(stop)
				wg.Wait()
				t.Fatalf("round %d check %d: a revoked token verified after its invalidation", round, i)
			}
		}
		close(stop)
		wg.Wait()
	}
}

// A fill that began before an invalidation and stores only once the
// tombstone has been swept stores an entry that is already dead.
func TestPrincipalCache_TombstoneOutlivesAStaleFill(t *testing.T) {
	c, clock := newTestCache()
	ctx := context.Background()
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.get(ctx, "k", func(context.Context) (auth.Principal, *time.Time, error) {
			close(started)
			<-release
			return auth.Principal{TenantID: "stale"}, nil, nil
		})
	}()
	<-started
	c.invalidateToken("k")
	clock.Advance(principalCacheTTL)
	now := clock.Now()
	c.tombstones.DeleteFunc(func(_ string, t tombstone) bool { return !now.Before(t.until) })
	if n := c.tombstones.Len(); n != 0 {
		t.Fatalf("tombstones = %d after their TTL, want 0", n)
	}
	close(release)
	<-done
	var fresh atomic.Int64
	if p, _ := c.get(ctx, "k", countingFill(&fresh, "fresh", nil)); p.TenantID != "fresh" || fresh.Load() != 1 {
		t.Fatalf("served %+v, want a refill", p)
	}
}

// Tombstones are bounded: past the bound one token's invalidation becomes a
// global one, and the tombstones it makes moot are dropped.
func TestPrincipalCache_TombstonesBounded(t *testing.T) {
	c, _ := newTestCache()
	epoch := c.epoch.Load()
	for i := range principalCacheMaxEntries + 10 {
		c.invalidateToken(fmt.Sprint("k", i))
	}
	if c.epoch.Load() == epoch {
		t.Fatal("overflowing the tombstones did not invalidate everything")
	}
	if n := c.tombstones.Len(); n >= principalCacheMaxEntries {
		t.Fatalf("tombstones = %d, want them dropped once moot", n)
	}
}

// changedToken tells the other instances which token changed, or that
// everything changed when no one-token notifier is set.
func TestPrincipalCache_ChangedTokenNotifies(t *testing.T) {
	c, _ := newTestCache()
	var all atomic.Int64
	fn := func() { all.Add(1) }
	c.notify.Store(&fn)
	key := strings.Repeat("\x01", 32)
	c.changedToken(key)
	waitFor(t, func() bool { return all.Load() == 1 })

	got := make(chan string, 1)
	one := func(tokenHash string) { got <- tokenHash }
	c.notifyToken.Store(&one)
	epoch := c.epoch.Load()
	c.changedToken(key)
	if h := <-got; h != hex.EncodeToString([]byte(key)) {
		t.Fatalf("notified %q", h)
	}
	if c.epoch.Load() != epoch || all.Load() != 1 {
		t.Fatal("a one-token change invalidated or notified everything")
	}
}

// An instance told of one token by something other than a token hash drops
// everything.
func TestStore_InvalidateTokenPrincipalMalformed(t *testing.T) {
	s := &Store{principals: newPrincipalCache()}
	for _, h := range []string{"", "zz", "abcd"} {
		epoch := s.principals.epoch.Load()
		s.InvalidateTokenPrincipal(h)
		if s.principals.epoch.Load() == epoch {
			t.Errorf("InvalidateTokenPrincipal(%q) did not invalidate everything", h)
		}
	}
	epoch := s.principals.epoch.Load()
	s.InvalidateTokenPrincipal(strings.Repeat("ab", 32))
	if s.principals.epoch.Load() != epoch || s.principals.tombstones.Len() != 1 {
		t.Fatal("a token hash did not invalidate that token alone")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
