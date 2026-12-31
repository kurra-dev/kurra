package minage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func explain(t *testing.T, c *Checker, timer *fakeTimer) cache.AgeExplanation {
	t.Helper()
	got, err := c.ExplainAge(context.Background(), testPrincipal, testArtifact, timer)
	if err != nil {
		t.Fatalf("ExplainAge: %v", err)
	}
	return got
}

func TestExplainAge_States(t *testing.T) {
	old := testNow.Add(-30 * 24 * time.Hour)
	fresh := testNow.Add(-24 * time.Hour)

	t.Run("not applicable", func(t *testing.T) {
		if got := explain(t, newChecker(sevenDays, nil), &fakeTimer{}); got.State != cache.AgeNotApplicable {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("no policy", func(t *testing.T) {
		timer := timerAt("1", old)
		if got := explain(t, newChecker(noPolicy, nil), timer); got.State != cache.AgeNoPolicy || timer.calls.Load() != 0 {
			t.Fatalf("got %+v, %d lookups", got, timer.calls.Load())
		}
	})
	t.Run("allowed", func(t *testing.T) {
		got := explain(t, newChecker(sevenDays, nil), timerAt("1", old))
		if got.State != cache.AgeAllowed || got.Blocked || got.PolicyAge != 7*24*time.Hour || !got.ReleasedAt.Equal(old) {
			t.Fatalf("got %+v", got)
		}
		if !strings.Contains(got.Reason, "released 30 days ago; policy requires 7 days") {
			t.Fatalf("reason = %q", got.Reason)
		}
	})
	t.Run("blocked", func(t *testing.T) {
		got := explain(t, newChecker(sevenDays, nil), timerAt("1", fresh))
		if got.State != cache.AgeBlocked || !got.Blocked || !got.AvailableAt.Equal(fresh.Add(7*24*time.Hour)) {
			t.Fatalf("got %+v", got)
		}
		if !strings.Contains(got.Reason, "available") {
			t.Fatalf("reason = %q", got.Reason)
		}
	})
	t.Run("unknown blocks by default", func(t *testing.T) {
		got := explain(t, newChecker(sevenDays, nil), &fakeTimer{version: "1", times: map[string]time.Time{}})
		if got.State != cache.AgeUnknown || !got.Blocked {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("unknown allowed by policy", func(t *testing.T) {
		allow := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeUnknownActionKey: "allow"}
		got := explain(t, newChecker(allow, nil), &fakeTimer{version: "1", times: map[string]time.Time{}})
		if got.State != cache.AgeUnknown || got.Blocked || got.Reason == "" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("waived by an exemption", func(t *testing.T) {
		c := newChecker(sevenDays, nil)
		c.Exemptions = fakeExemptions{ex: Exemption{Exempt: true, Reason: "approved by triage"}}
		got := explain(t, c, timerAt("1", fresh))
		if got.State != cache.AgeAllowed || got.Blocked || got.Waived != "approved by triage" {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("waived as a security fix", func(t *testing.T) {
		bypass := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "auto"}
		c := newChecker(bypass, nil)
		c.Fixes = fakeFixes{fixes: true}
		got := explain(t, c, timerAt("1", fresh))
		if got.State != cache.AgeAllowed || got.Waived != "fixes a known advisory" || !strings.Contains(got.Reason, "waived") {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestExplainAge_Errors(t *testing.T) {
	c := newChecker(sevenDays, nil)
	c.Settings = fakeSettings{err: errors.New("settings down")}
	if _, err := c.ExplainAge(context.Background(), testPrincipal, testArtifact, timerAt("1", testNow)); err == nil {
		t.Fatal("a settings error must surface")
	}
}

// A caller whose deadline passes is told so rather than shown "unknown".
func TestExplainAge_ALookupThatRunsOutOfTimeIsAnError(t *testing.T) {
	slow := &fakeTimer{version: "1", times: map[string]time.Time{"1": testNow}, delay: 300 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := newChecker(sevenDays, nil).ExplainAge(ctx, testPrincipal, testArtifact, slow); err == nil {
		t.Fatal("a lookup past the caller's deadline must be an error, not unknown")
	}
}
