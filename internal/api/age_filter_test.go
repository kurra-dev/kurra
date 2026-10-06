package api

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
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

func TestAgeFilter_NilIsPassThrough(t *testing.T) {
	var f *ageFilter
	if f.Active() || f.Hides("1.0.0", time.Time{}) || f.Times([]string{"1.0.0"}) != nil {
		t.Fatal("a nil filter must change nothing")
	}
}

func TestAgeFilter_AppliesTheRule(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	f := &ageFilter{ctx: context.Background(), rule: ageTestRule{cutoff: cutoff, times: map[string]time.Time{"1.0.0": cutoff.Add(-time.Hour)}}}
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
