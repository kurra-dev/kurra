package epss

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		p    float64
		want Tier
	}{
		{1, TierVeryHigh},
		{0.9, TierVeryHigh},
		{0.8999, TierHigh},
		{0.5, TierHigh},
		{0.4999, TierModerate},
		{0.2, TierModerate},
		{0.1999, TierLow},
		{0.05, TierLow},
		{0.0499, TierVeryLow},
		{0, TierVeryLow},
	}
	for _, tc := range cases {
		if got := Classify(tc.p); got != tc.want {
			t.Errorf("Classify(%v) = %s, want %s", tc.p, got, tc.want)
		}
	}
}

func TestCVEIDs(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		aliases []string
		want    []string
	}{
		{"primary id", "CVE-2026-1234", nil, []string{"CVE-2026-1234"}},
		{"aliases only", "GHSA-aaaa-bbbb-cccc", []string{"CVE-2026-1234", "CVE-2026-5678"}, []string{"CVE-2026-1234", "CVE-2026-5678"}},
		{"case and space", " cve-2026-1234 ", nil, []string{"CVE-2026-1234"}},
		{"duplicates collapse in first-seen order", "CVE-2026-2", []string{"CVE-2026-1111", "cve-2026-1111", "CVE-2026-22222"}, []string{"CVE-2026-1111", "CVE-2026-22222"}},
		{"junk is dropped", "GHSA-x", []string{"CVE-26-1", "CVE-2026-123", "CVE-2026-1234-5", "CVE-2026-12345x", "", "PYSEC-2024-1"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CVEIDs(tc.id, tc.aliases); !slices.Equal(got, tc.want) {
				t.Errorf("CVEIDs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGate(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	state := State{ScoreDate: day(22), RowCount: 1000}
	counts := func(n int) func() (int, error) { return func() (int, error) { return n, nil } }
	boom := func() (int, error) { return 0, errors.New("boom") }

	cases := []struct {
		name  string
		state State
		date  time.Time
		force bool
		count func() (int, error)
		want  bool
	}{
		{"never synced", State{}, day(22), false, boom, true},
		{"newer feed", state, day(23), false, boom, true},
		{"same date, full table", state, day(22), false, counts(1000), false},
		{"older date, full table", state, day(21), false, counts(1000), false},
		{"same date, table at the floor", state, day(22), false, counts(500), false},
		{"same date, table under the floor", state, day(22), false, counts(499), true},
		{"forced", state, day(22), true, boom, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Gate(tc.state, tc.date, tc.force, tc.count)
			if err != nil || got != tc.want {
				t.Errorf("Gate = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	if _, err := Gate(state, day(22), false, boom); err == nil {
		t.Error("a failing row count must surface")
	}
}

func TestRowFloor(t *testing.T) {
	if got := RowFloor(0); got != 0 {
		t.Errorf("RowFloor(0) = %d", got)
	}
	if got := RowFloor(394000); got != 197000 {
		t.Errorf("RowFloor(394000) = %d, want half", got)
	}
}
