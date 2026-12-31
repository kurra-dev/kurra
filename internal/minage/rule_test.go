package minage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

func ruleFor(t *testing.T, c *Checker, timer *fakeTimer) interface {
	Refusal(context.Context, string, time.Time) string
	ReleaseTimes(context.Context, []string) map[string]time.Time
} {
	t.Helper()
	r, err := c.AgeRule(context.Background(), testPrincipal, testArtifact, timer)
	if err != nil || r == nil {
		t.Fatalf("AgeRule = %v, %v; want a rule", r, err)
	}
	return r
}

func TestAgeRule_NilWhenNothingToFilter(t *testing.T) {
	covered := &fakeTimer{version: "1"}

	r, err := newChecker(noPolicy, nil).AgeRule(context.Background(), testPrincipal, testArtifact, covered)
	if r != nil || err != nil {
		t.Fatalf("no policy: %v, %v", r, err)
	}
	r, err = newChecker(sevenDays, nil).AgeRule(context.Background(), testPrincipal, testArtifact, &fakeTimer{})
	if r != nil || err != nil {
		t.Fatalf("uncovered ecosystem: %v, %v", r, err)
	}
	c := newChecker(sevenDays, nil)
	c.Settings = fakeSettings{err: errors.New("settings down")}
	if _, err := c.AgeRule(context.Background(), testPrincipal, testArtifact, covered); err == nil {
		t.Fatal("a settings failure must surface so the caller can decide")
	}
}

func TestAgeRule_Refusal(t *testing.T) {
	r := ruleFor(t, newChecker(sevenDays, nil), &fakeTimer{version: "1"})
	ctx := context.Background()
	reason := r.Refusal(ctx, "2.0.0", testNow.Add(-time.Hour))
	if reason == "" {
		t.Fatal("a fresh version must be refused")
	}
	if !strings.Contains(reason, "policy requires 7 days") {
		t.Fatalf("the reason must state the policy's age, got %q", reason)
	}
	if got := r.Refusal(ctx, "1.0.0", testNow.Add(-30*24*time.Hour)); got != "" {
		t.Fatalf("an old version must be allowed, got %q", got)
	}
	if got := r.Refusal(ctx, "3.0.0", time.Time{}); !strings.Contains(got, "release time unknown") {
		t.Fatalf("an unknown time is refused under the default, got %q", got)
	}
	allow := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeUnknownActionKey: "allow"}
	if got := ruleFor(t, newChecker(allow, nil), &fakeTimer{version: "1"}).Refusal(ctx, "3.0.0", time.Time{}); got != "" {
		t.Fatalf("an unknown time is allowed when the policy allows it, got %q", got)
	}
}

func TestAgeRule_HonoursExemptionsAndFixes(t *testing.T) {
	ctx := context.Background()
	fresh := testNow.Add(-time.Hour)

	c := newChecker(sevenDays, nil)
	c.Exemptions = fakeExemptions{ex: Exemption{Exempt: true}}
	if ruleFor(t, c, &fakeTimer{version: "1"}).Refusal(ctx, "2.0.0", fresh) != "" {
		t.Fatal("an exempt version must be allowed")
	}
	c = newChecker(sevenDays, nil)
	c.Exemptions = fakeExemptions{err: errors.New("down")}
	if ruleFor(t, c, &fakeTimer{version: "1"}).Refusal(ctx, "2.0.0", fresh) == "" {
		t.Fatal("a failed exemption lookup leaves the version refused")
	}

	bypass := map[string]any{tenancy.MinAgeDaysKey: 7.0, tenancy.MinAgeSecurityFixBypassKey: "auto"}
	c = newChecker(bypass, nil)
	c.Fixes = fakeFixes{fixes: true}
	if ruleFor(t, c, &fakeTimer{version: "1"}).Refusal(ctx, "2.0.0", fresh) != "" {
		t.Fatal("a security fix must be allowed when the bypass is on")
	}
	c = newChecker(sevenDays, nil)
	c.Fixes = fakeFixes{fixes: true}
	if ruleFor(t, c, &fakeTimer{version: "1"}).Refusal(ctx, "2.0.0", fresh) == "" {
		t.Fatal("a security fix stays refused when the bypass is off")
	}
}

func TestAgeRule_ReleaseTimes_OneReadAnswersThePackage(t *testing.T) {
	old := testNow.Add(-30 * 24 * time.Hour)
	timer := &fakeTimer{version: "1", times: map[string]time.Time{"1.0.0": old, "1.1.0": old, "1.2.0": testNow}}
	r := ruleFor(t, newChecker(sevenDays, newMemStore()), timer)

	got := r.ReleaseTimes(context.Background(), []string{"1.0.0", "1.1.0", "1.2.0", "9.9.9"})
	if len(got) != 3 || !got["1.0.0"].Equal(old) || !got["1.2.0"].Equal(testNow) {
		t.Fatalf("got %v", got)
	}
	if _, ok := got["9.9.9"]; ok {
		t.Fatal("an unresolved version must be absent")
	}
	// 9.9.9 is the only version the store cannot answer, so it costs one more
	// read; the other three cost the first read alone.
	if n := timer.calls.Load(); n != 2 {
		t.Fatalf("upstream read %d times, want 2", n)
	}
}

func TestAgeRule_ReleaseTimes_PerVersionUpstream(t *testing.T) {
	old := testNow.Add(-30 * 24 * time.Hour)
	times := map[string]time.Time{}
	versions := make([]string, 0, 20)
	for i := range 20 {
		v := "v1." + string(rune('a'+i))
		times[v] = old.Add(time.Duration(i) * time.Hour)
		versions = append(versions, v)
	}
	timer := &fakeTimer{version: "v1.a", times: times, perVersion: true, delay: 5 * time.Millisecond}
	r := ruleFor(t, newChecker(sevenDays, newMemStore()), timer)

	got := r.ReleaseTimes(context.Background(), versions)
	if len(got) != 20 {
		t.Fatalf("resolved %d of 20 versions", len(got))
	}
	for v, at := range times {
		if !got[v].Equal(at) {
			t.Fatalf("%s = %v, want %v", v, got[v], at)
		}
	}
	// A second pass is answered from memory and the store.
	before := timer.calls.Load()
	r.ReleaseTimes(context.Background(), versions)
	if timer.calls.Load() != before {
		t.Fatal("resolved versions must not be read again")
	}
}
