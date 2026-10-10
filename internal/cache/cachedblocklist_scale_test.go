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

// A cache that is full stays cheap per call. Evicting by scanning for the best
// victim makes every insert into a full cache cost the size of the cache, which
// turns the moment the cache is most needed into the moment it is slowest.
func TestCachedBlocklist_AFullCacheStaysFastAndBounded(t *testing.T) {
	const bound = 5000
	c := NewCachedBlocklistChecker(allowAll{}, WithBlocklistCacheMaxEntries(bound))
	p := auth.Principal{TenantID: "t1"}

	start := time.Now()
	for i := range 300_000 {
		art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprint("pkg-", i), Path: "p.tgz"}
		if _, err := c.Check(context.Background(), p, art); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("300,000 inserts into a full cache took %v", elapsed)
	}
	// The bound is per shard, so it holds to within a shard's rounding.
	if n := c.size(); n > bound+64 {
		t.Fatalf("%d entries held, bound %d", n, bound)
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
