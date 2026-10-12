package api

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ageTestRule is a cache.AgeRule for handler tests: it refuses any version
// published after cutoff, or with no known time, as a 7-day policy would, and
// answers lookups from times.
type ageTestRule struct {
	cutoff time.Time
	times  map[string]time.Time
}

const ageTestReason = "released 1 day ago; policy requires 7 days (available 2026-10-12)"

func (r ageTestRule) Refusal(_ context.Context, _ string, releasedAt time.Time) string {
	if releasedAt.IsZero() || releasedAt.After(r.cutoff) {
		return ageTestReason
	}
	return ""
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

func TestListingMarks_NilMarksNothing(t *testing.T) {
	var m *listingMarks
	if m.Active() || m.Mark("1.0.0", time.Time{}) != "" || m.Times([]string{"1.0.0"}) != nil {
		t.Fatal("a nil marker must change nothing")
	}
}

// With neither a refused version nor an age rule there is nothing to mark.
func TestNewListingMarks_NothingToMark(t *testing.T) {
	deps := Deps{BlockedArtifacts: &fakeBlockedStore{}}
	if newListingMarks(context.Background(), deps, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "pkg"}, nil).Active() {
		t.Fatal("no refused versions and no rule: no marker")
	}
}

// A refused version is marked with the gate's reason; the age rule marks the
// rest; an allowed version is not marked.
func TestListingMarks_Mark(t *testing.T) {
	store := &fakeBlockedStore{active: []blockindex.RefusedFile{{Version: "2.0.0", Path: "pkg-2.0.0.tgz", Reasons: []string{"flagged"}}}}
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	art := registry.Artifact{Ecosystem: "npm", Name: "pkg"}
	m := &listingMarks{
		ctx: context.Background(), art: art,
		rule:    ageTestRule{cutoff: cutoff},
		refused: refusedMarker(context.Background(), Deps{BlockedArtifacts: store}, auth.Principal{TenantID: "t1"}, art),
	}

	if got, want := m.Mark("2.0.0", cutoff.Add(-time.Hour)), "Access is denied: pkg 2.0.0 is blocked by kurra policy: flagged. Ask an administrator to review this decision."; got != want {
		t.Fatalf("refused version: %q, want %q", got, want)
	}
	want := "Access is denied: pkg 3.0.0 is blocked by kurra's minimum release age policy: " + ageTestReason + ". Ask an administrator to review this decision."
	if got := m.Mark("3.0.0", cutoff.Add(time.Hour)); got != want {
		t.Fatalf("too-new version: %q, want %q", got, want)
	}
	if got := m.Mark("1.0.0", cutoff.Add(-time.Hour)); got != "" {
		t.Fatalf("an old, unrefused version is not marked, got %q", got)
	}
}

// A PyPI listing is keyed by file name, and the message names the version.
func TestListingMarks_PyPIFileName(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	m := &listingMarks{ctx: context.Background(), art: registry.Artifact{Ecosystem: "pypi", Name: "foo"}, rule: ageTestRule{cutoff: cutoff}}
	got := m.Mark("foo-2.0.tar.gz", cutoff.Add(time.Hour))
	want := "Access is denied: foo 2.0 is blocked by kurra's minimum release age policy: " + ageTestReason + ". Ask an administrator to review this decision."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRefusedMarker(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "pkg"}
	principal := auth.Principal{TenantID: "t1"}
	store := &fakeBlockedStore{active: []blockindex.RefusedFile{
		{Version: "2.0.0", Path: "pkg-2.0.0.tgz", Reasons: []string{"flagged"}},
		{Path: "pkg-3.0.0.tgz"},
	}}
	mark := refusedMarker(context.Background(), Deps{BlockedArtifacts: store}, principal, art)
	if mark == nil {
		t.Fatal("refused versions give a marker")
	}
	want := "Access is denied: pkg 2.0.0 is blocked by kurra policy: flagged. Ask an administrator to review this decision."
	if got := mark("2.0.0"); got != want {
		t.Fatalf("mark(2.0.0) = %q, want %q", got, want)
	}
	if mark("1.0.0") != "" || mark("") != "" {
		t.Fatal("only refused versions are marked")
	}

	store.active = nil
	if refusedMarker(context.Background(), Deps{BlockedArtifacts: store}, principal, art) != nil {
		t.Fatal("nothing refused: no marker")
	}
}
