package cache

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

func checkTwice(t *testing.T, c *CachedBlocklistChecker, tenant string, art registry.Artifact) {
	t.Helper()
	for range 2 {
		if _, err := c.Check(context.Background(), auth.Principal{TenantID: tenant}, art); err != nil {
			t.Fatalf("Check: %v", err)
		}
	}
}

// A tenant's settings changed: every decision cached for it goes, and no one
// else's.
func TestCachedBlocklistChecker_InvalidateTenant(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	a := registry.Artifact{Ecosystem: "npm", Name: "a", Path: "a-1.tgz"}
	b := registry.Artifact{Ecosystem: "apt", Name: "b", Path: "pool/b.deb"}

	checkTwice(t, c, "t1", a)
	checkTwice(t, c, "t1", b)
	checkTwice(t, c, "t2", a)
	if got := inner.calls.Load(); got != 3 {
		t.Fatalf("setup: inner called %d times, want 3", got)
	}

	c.InvalidateTenant("t1")
	checkTwice(t, c, "t1", a)
	checkTwice(t, c, "t1", b)
	checkTwice(t, c, "t2", a)
	if got := inner.calls.Load(); got != 5 {
		t.Fatalf("inner called %d times, want 5: both of t1's refreshed, t2's left cached", got)
	}
}

// An organization's settings changed: every tenant inherits them.
func TestCachedBlocklistChecker_InvalidateAll(t *testing.T) {
	inner := &countingBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c := NewCachedBlocklistChecker(inner)
	a := registry.Artifact{Ecosystem: "npm", Name: "a", Path: "a-1.tgz"}

	checkTwice(t, c, "t1", a)
	checkTwice(t, c, "t2", a)
	c.InvalidateAll()
	checkTwice(t, c, "t1", a)
	checkTwice(t, c, "t2", a)
	if got := inner.calls.Load(); got != 4 {
		t.Fatalf("inner called %d times, want 4: each tenant refreshed once", got)
	}
}

// A decision computed while an invalidation landed may have read what it
// invalidated: it answers that caller, but is not kept.
func TestCachedBlocklistChecker_AnInvalidationDuringACheckIsNotUndone(t *testing.T) {
	var c *CachedBlocklistChecker
	inner := &invalidatingChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	c = NewCachedBlocklistChecker(inner)
	inner.during = func() { c.Invalidate("t1", "npm", "a") }
	a := registry.Artifact{Ecosystem: "npm", Name: "a", Path: "a-1.tgz"}

	checkTwice(t, c, "t1", a)
	if got := inner.calls; got != 2 {
		t.Fatalf("inner called %d times, want 2: the check an invalidation interrupted must not be cached", got)
	}
}

type invalidatingChecker struct {
	verdict policy.Verdict
	calls   int
	during  func()
}

func (i *invalidatingChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	i.calls++
	if i.calls == 1 && i.during != nil {
		i.during()
	}
	return i.verdict, nil
}
