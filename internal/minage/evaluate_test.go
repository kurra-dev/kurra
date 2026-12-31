package minage

import (
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	policy := tenancy.MinAgePolicy{Age: week, BlockUnknown: true}

	cases := []struct {
		name        string
		in          Input
		blocked     bool
		reasonHas   string
		waivedHas   string
		wantAvailAt time.Time
	}{
		{"no policy", Input{Now: now, ReleasedAt: now}, false, "", "", time.Time{}},
		{"old enough", Input{Now: now, Policy: policy, ReleasedAt: now.Add(-8 * 24 * time.Hour)}, false, "", "", now.Add(-24 * time.Hour)},
		{"exactly old enough", Input{Now: now, Policy: policy, ReleasedAt: now.Add(-week)}, false, "", "", now},
		{"too new", Input{Now: now, Policy: policy, ReleasedAt: now.Add(-2 * 24 * time.Hour)}, true, "released 2 days ago; policy requires 7 days (available 2026-10-12)", "", now.Add(5 * 24 * time.Hour)},
		{"released in the future", Input{Now: now, Policy: policy, ReleasedAt: now.Add(time.Hour)}, true, "released 0 minutes ago", "", now.Add(week + time.Hour)},
		{"unknown blocks", Input{Now: now, Policy: policy}, true, "release time unknown", "", time.Time{}},
		{"unknown allowed", Input{Now: now, Policy: tenancy.MinAgePolicy{Age: week}}, false, "", "", time.Time{}},
		{"exempt", Input{Now: now, Policy: policy, ReleasedAt: now, Exemption: Exemption{Exempt: true, Reason: "approved by triage"}}, false, "", "approved by triage", now.Add(week)},
		{"exempt covers unknown", Input{Now: now, Policy: policy, Exemption: Exemption{Exempt: true}}, false, "", "exempt", time.Time{}},
		{"fix bypass on", Input{Now: now, Policy: tenancy.MinAgePolicy{Age: week, SecurityFixBypass: true}, ReleasedAt: now, FixesAdvisory: true}, false, "", "fixes a known advisory", now.Add(week)},
		{"fix bypass off", Input{Now: now, Policy: policy, ReleasedAt: now, FixesAdvisory: true}, true, "released 0 minutes ago", "", now.Add(week)},
		{"fix bypass on but not a fix", Input{Now: now, Policy: tenancy.MinAgePolicy{Age: week, SecurityFixBypass: true}, ReleasedAt: now}, true, "policy requires 7 days", "", now.Add(week)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Evaluate(tc.in)
			if got.Blocked != tc.blocked {
				t.Fatalf("blocked = %v, want %v (%+v)", got.Blocked, tc.blocked, got)
			}
			if !strings.Contains(got.Reason, tc.reasonHas) {
				t.Fatalf("reason %q lacks %q", got.Reason, tc.reasonHas)
			}
			if !strings.Contains(got.Waived, tc.waivedHas) || (tc.waivedHas != "" && got.Waived == "") {
				t.Fatalf("waived %q lacks %q", got.Waived, tc.waivedHas)
			}
			if !got.AvailableAt.Equal(tc.wantAvailAt) {
				t.Fatalf("available at %v, want %v", got.AvailableAt, tc.wantAvailAt)
			}
		})
	}
}

func TestFormatAge(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Minute, "30 minutes"},
		{time.Hour, "1 hour"},
		{5 * time.Hour, "5 hours"},
		{24 * time.Hour, "1 day"},
		{36 * time.Hour, "1 day"},
		{7 * 24 * time.Hour, "7 days"},
		{90 * 24 * time.Hour, "90 days"},
		{0, "0 minutes"},
		{59*time.Minute + 59*time.Second, "59 minutes"},
	}
	for _, tc := range cases {
		if got := formatAge(tc.d); got != tc.want {
			t.Errorf("formatAge(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
