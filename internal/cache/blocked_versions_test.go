package cache

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// perVersionBlocklist blocks the versions in block, one Check at a time.
type perVersionBlocklist struct {
	block  map[string]policy.Decision
	checks int
	err    error
}

func (b *perVersionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.checks++
	if b.err != nil {
		return policy.Verdict{}, b.err
	}
	if d, ok := b.block[art.Version]; ok {
		return policy.Verdict{Decision: d, Reasons: []string{"set by test"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// batchBlocklist is perVersionBlocklist that also judges versions together.
type batchBlocklist struct {
	perVersionBlocklist
	batches int
}

func (b *batchBlocklist) CheckVersions(ctx context.Context, p auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	b.batches++
	out := map[string]policy.Verdict{}
	for _, v := range versions {
		a := art
		a.Version = v
		verdict, err := b.perVersionBlocklist.Check(ctx, p, a)
		if err != nil {
			return nil, err
		}
		if verdict.Decision != policy.Allow {
			out[v] = verdict
		}
	}
	return out, nil
}

// A listing's verdicts are cached like a download's, and the invalidation an
// override change sends drops them, so the next listing asks again.
func TestCachedBlocklistChecker_CheckVersions(t *testing.T) {
	ctx := context.Background()
	p := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Hosted: true}
	versions := []string{"1.0.0", "1.1.0"}
	inner := &batchBlocklist{perVersionBlocklist: perVersionBlocklist{block: map[string]policy.Decision{}}}
	c := NewCachedBlocklistChecker(inner)

	ask := func(vs []string) map[string]policy.Verdict {
		t.Helper()
		got, err := c.CheckVersions(ctx, p, art, vs)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := ask(versions); len(got) != 0 {
		t.Fatalf("verdicts = %v, want none with nothing blocked", got)
	}
	ask(versions)
	if inner.batches != 1 {
		t.Fatalf("inner asked %d times for the same listing, want once", inner.batches)
	}

	inner.block["1.1.0"] = policy.Block
	// An override of the hosted package is written under its hosted name.
	c.Invalidate("t1", "npm-published", "left-pad")
	if got := ask(versions); got["1.1.0"].Decision != policy.Block || inner.batches != 2 {
		t.Fatalf("after invalidation: verdicts %v after %d lookups, want 1.1.0 blocked after 2", got, inner.batches)
	}

	ask(append(versions, "1.2.0"))
	if inner.batches != 3 {
		t.Fatalf("a listing with a new version was answered from the old entry")
	}

	c.Invalidate("t1", "npm", "other")
	ask(versions)
	if inner.batches != 3 {
		t.Fatalf("invalidating another package dropped this one's entry")
	}

	inner.err = errors.New("store down")
	c.InvalidateTenant("t1")
	if _, err := c.CheckVersions(ctx, p, art, versions); err == nil {
		t.Fatal("a failed lookup was answered")
	}
	inner.err = nil
	if got := ask(versions); got["1.1.0"].Decision != policy.Block {
		t.Fatalf("after a failure: verdicts %v, want the lookup retried", got)
	}
}

func TestBlockedVersions(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Hosted: true}
	versions := []string{"1.0.0", "1.1.0", "2.0.0"}
	newGateway := func(b BlocklistChecker) (*Gateway, *recordedRefusals) {
		gw := New(storagetest.Shared{Store: memstore.New()})
		recorded := &recordedRefusals{}
		gw.Refusals = recorded
		gw.Blocklist = b
		return gw, recorded
	}
	block := map[string]policy.Decision{"1.0.0": policy.Block, "1.1.0": policy.Warn}

	t.Run("batch", func(t *testing.T) {
		b := &batchBlocklist{perVersionBlocklist: perVersionBlocklist{block: block}}
		gw, recorded := newGateway(NewCachedBlocklistChecker(b))
		got, err := gw.BlockedVersions(t.Context(), auth.Principal{TenantID: "t1"}, art, versions)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got["1.0.0"].Decision != policy.Block {
			t.Fatalf("blocked = %v, want only 1.0.0", got)
		}
		if b.batches != 1 {
			t.Fatalf("batches = %d, want the cache to forward one", b.batches)
		}
		if len(recorded.events) != 0 {
			t.Fatalf("a listing recorded refusals: %+v", recorded.events)
		}
	})

	t.Run("per_version", func(t *testing.T) {
		b := &perVersionBlocklist{block: block}
		gw, recorded := newGateway(b)
		got, err := gw.BlockedVersions(t.Context(), auth.Principal{TenantID: "t1"}, art, versions)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got["1.0.0"].Decision != policy.Block || b.checks != len(versions) {
			t.Fatalf("blocked = %v after %d checks, want only 1.0.0 after %d", got, b.checks, len(versions))
		}
		if len(recorded.events) != 0 {
			t.Fatalf("a listing recorded refusals: %+v", recorded.events)
		}
	})

	t.Run("error", func(t *testing.T) {
		gw, _ := newGateway(&perVersionBlocklist{err: errors.New("store down")})
		if _, err := gw.BlockedVersions(t.Context(), auth.Principal{TenantID: "t1"}, art, versions); err == nil {
			t.Fatal("a failing blocklist reported nothing blocked")
		}
	})

	t.Run("no_blocklist", func(t *testing.T) {
		gw, _ := newGateway(nil)
		if got, err := gw.BlockedVersions(t.Context(), auth.Principal{TenantID: "t1"}, art, versions); err != nil || len(got) != 0 {
			t.Fatalf("blocked = %v, err %v; want nothing", got, err)
		}
	})
}
