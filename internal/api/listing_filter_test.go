package api

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// ageTestRule is a cache.AgeRule for handler tests: it hides any version
// published after cutoff, or with no known time, and answers lookups from
// times.
type ageTestRule struct {
	cutoff time.Time
	times  map[string]time.Time
}

func (r ageTestRule) Hides(_ context.Context, _ string, releasedAt time.Time) bool {
	return releasedAt.IsZero() || releasedAt.After(r.cutoff)
}

func (r ageTestRule) ReleaseTimes(_ context.Context, versions []string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, v := range versions {
		if t, ok := r.times[v]; ok {
			out[v] = t
		}
	}
	return out
}

// ageTestChecker is a cache.AgeChecker and AgeRuler that never refuses a
// download and hands out rule (nil: no policy). Set it as Gateway.Age.
type ageTestChecker struct{ rule cache.AgeRule }

func (ageTestChecker) CheckAge(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeVerdict, error) {
	return cache.AgeVerdict{}, nil
}

func (c ageTestChecker) AgeRule(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeRule, error) {
	return c.rule, nil
}

func TestListingFilter_NilIsPassThrough(t *testing.T) {
	var f *listingFilter
	if f.Active() || f.Hides("1.0.0", time.Time{}) || f.Times([]string{"1.0.0"}) != nil {
		t.Fatal("a nil filter must change nothing")
	}
}

// Refused versions and files are hidden even with no age rule, and Times is
// not needed for them.
func TestListingFilter_HidesRefusedVersions(t *testing.T) {
	store := &fakeBlockedStore{active: []blockindex.RefusedFile{{Version: "2.0.0", Path: "pkg-2.0.0.tgz"}, {Path: "dir/requests-2.31.0.tar.gz"}}}
	deps := Deps{BlockedArtifacts: store}
	f := newListingFilter(context.Background(), deps, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "pkg"}, nil)
	if !f.Active() {
		t.Fatal("refused versions make the filter active")
	}
	if !f.Hides("2.0.0", time.Time{}) || !f.Hides("requests-2.31.0.tar.gz", time.Time{}) || f.Hides("1.0.0", time.Time{}) {
		t.Fatal("Hides must hide exactly the refused versions and files")
	}
	if f.Times([]string{"1.0.0"}) != nil {
		t.Fatal("without an age rule there are no times to resolve")
	}

	store.active = nil
	if newListingFilter(context.Background(), deps, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "pkg"}, nil).Active() {
		t.Fatal("nothing refused and no rule: no filter")
	}
}

type spyListingRecorder struct{ listed []string }

func (s *spyListingRecorder) Record(context.Context, blockindex.Event) {}

func (s *spyListingRecorder) RecordListing(_ context.Context, tenantID, ecosystem, name string) {
	s.listed = append(s.listed, tenantID+"/"+ecosystem+"/"+name)
}

// A listing that hides refused versions is counted against them; one that
// hides nothing is not.
func TestListingFilter_RecordsListingThatHides(t *testing.T) {
	spy := &spyListingRecorder{}
	gw := cache.New(registry.NewManager(), storagetest.Shared{Store: memstore.New()})
	gw.Refusals = spy
	store := &fakeBlockedStore{active: []blockindex.RefusedFile{{Version: "2.2.0"}}}
	deps := Deps{Gateway: gw, BlockedArtifacts: store}
	art := registry.Artifact{Ecosystem: "npm", Name: "multer"}

	newListingFilter(context.Background(), deps, auth.Principal{TenantID: "t1"}, art, nil)
	store.active = nil
	newListingFilter(context.Background(), deps, auth.Principal{TenantID: "t1"}, art, nil)
	if len(spy.listed) != 1 || spy.listed[0] != "t1/npm/multer" {
		t.Fatalf("listed = %v, want one listing counted", spy.listed)
	}
}

func TestListingFilter_AppliesTheRule(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	f := &listingFilter{ctx: context.Background(), rule: ageTestRule{cutoff: cutoff, times: map[string]time.Time{"1.0.0": cutoff.Add(-time.Hour)}}}
	if !f.Active() {
		t.Fatal("a filter with a rule is active")
	}
	if f.Hides("1.0.0", cutoff.Add(-time.Hour)) || !f.Hides("2.0.0", cutoff.Add(time.Hour)) || !f.Hides("3.0.0", time.Time{}) {
		t.Fatal("Hides must follow the rule")
	}
	if got := f.Times([]string{"1.0.0", "9.9.9"}); len(got) != 1 {
		t.Fatalf("Times = %v", got)
	}
}
