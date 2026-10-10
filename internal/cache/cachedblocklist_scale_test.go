package cache

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fillPastTheBound inserts n distinct verdicts into a cache bounded at bound and
// reports how long that took and how many entries it holds.
func fillPastTheBound(t *testing.T, bound, n int) (time.Duration, int) {
	t.Helper()
	c := NewCachedBlocklistChecker(allowAll{}, WithBlocklistCacheMaxEntries(bound))
	p := auth.Principal{TenantID: "t1"}
	start := time.Now()
	for i := range n {
		art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprint("pkg-", i), Path: "p.tgz"}
		if _, err := c.Check(context.Background(), p, art); err != nil {
			t.Fatal(err)
		}
	}
	return time.Since(start), c.size()
}

// A cache that is full stays cheap per call, however large it is. Evicting by
// scanning for a victim makes every insert into a full cache cost the size of
// the cache, which turns the moment the cache is most needed into the moment it
// is slowest. Compared across two sizes, so the check does not depend on how
// fast the machine is.
func TestCachedBlocklist_AFullCacheStaysFastAndBounded(t *testing.T) {
	const n = 120_000
	small, smallHeld := fillPastTheBound(t, 2_000, n)
	large, largeHeld := fillPastTheBound(t, 40_000, n)

	// The bound is per shard, so it holds to within a shard's rounding.
	if smallHeld > 2_000+64 || largeHeld > 40_000+64 {
		t.Fatalf("held %d and %d entries, bounds 2000 and 40000", smallHeld, largeHeld)
	}
	// Twenty times the cache must not cost anything like twenty times the work.
	if floor := 50 * time.Millisecond; small < floor {
		small = floor
	}
	if large > 3*small {
		t.Fatalf("%d inserts took %v into a cache bounded at 2,000 and %v at 40,000: the cost of an insert grows with the cache", n, small, large)
	}
}

// An invalidation removes what it names and nothing else, across all shards.
func TestCachedBlocklist_InvalidateRemovesOnlyTheNamedPackage(t *testing.T) {
	c := NewCachedBlocklistChecker(allowAll{})
	p := auth.Principal{TenantID: "t1"}
	other := auth.Principal{TenantID: "t2"}
	for i := range 500 {
		_, _ = c.Check(context.Background(), p, registry.Artifact{Ecosystem: "npm", Name: "victim", Path: fmt.Sprint("v-", i, ".tgz")})
		_, _ = c.Check(context.Background(), p, registry.Artifact{Ecosystem: "npm", Name: "bystander", Path: fmt.Sprint("b-", i, ".tgz")})
		_, _ = c.Check(context.Background(), other, registry.Artifact{Ecosystem: "npm", Name: "victim", Path: fmt.Sprint("v-", i, ".tgz")})
	}
	c.Invalidate("t1", "npm", "victim")
	if n := c.size(); n != 1000 {
		t.Fatalf("%d entries left, want 1000 (everything but t1's victim)", n)
	}
}

// slowChecker answers after release is closed.
type slowChecker struct {
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (s *slowChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A lookup that was running when an invalidation landed may have read what the
// invalidation changed, so its answer is used but not kept.
func TestCachedBlocklist_AVerdictComputedAcrossAnInvalidationIsNotKept(t *testing.T) {
	inner := &slowChecker{release: make(chan struct{}), started: make(chan struct{})}
	c := NewCachedBlocklistChecker(inner)
	p := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "pkg", Path: "pkg.tgz"}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.Check(context.Background(), p, art)
	}()
	<-inner.started
	c.Invalidate("t1", "npm", "pkg")
	close(inner.release)
	<-done

	if n := c.size(); n != 0 {
		t.Fatalf("%d entries kept from a lookup that straddled an invalidation", n)
	}
}

// Many goroutines reading, writing and invalidating together stay consistent.
func TestCachedBlocklist_ConcurrentUseIsSafe(t *testing.T) {
	c := NewCachedBlocklistChecker(allowAll{}, WithBlocklistCacheMaxEntries(2000))
	var wg sync.WaitGroup
	var checks atomic.Int64
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := auth.Principal{TenantID: fmt.Sprint("t", g%3)}
			for i := range 3000 {
				art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprint("pkg-", i%700), Path: "p.tgz"}
				switch {
				case i%500 == 0:
					c.Invalidate(p.TenantID, "npm", art.Name)
				case i%1500 == 0:
					c.InvalidateTenant(p.TenantID)
				default:
					if _, err := c.Check(context.Background(), p, art); err != nil {
						t.Error(err)
						return
					}
					checks.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if checks.Load() == 0 {
		t.Fatal("no checks ran")
	}
}
