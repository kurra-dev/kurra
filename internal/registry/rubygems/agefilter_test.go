package rubygems

import (
	"testing"
	"time"
)

func TestFilterInfo(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	hides := func(_ string, at time.Time) bool { return at.IsZero() || at.After(cutoff) }
	hidesNew := func(_ string, at time.Time) bool { return at.After(cutoff) }

	const (
		old  = "1.0.0 dep:>= 1|checksum:aa,created_at:2026-01-01T00:00:00Z,ruby:>= 2.4.0, < 4\n"
		oldP = "1.0.0-x86_64-linux |checksum:bb,created_at:2026-01-01T00:00:00Z\n"
		newV = "2.0.0 |checksum:cc,created_at:2026-10-05T00:00:00Z\n"
		newP = "2.0.0-java |checksum:dd,created_at:2026-10-05T00:00:00Z\n"
		bare = "0.9.0 |checksum:ee\n"
	)
	tests := []struct {
		name        string
		in          string
		hides       func(string, time.Time) bool
		want        string
		wantChanged bool
	}{
		{"nothing hidden is identical", "---\n" + old + oldP, hides, "---\n" + old + oldP, false},
		{"new versions and platforms dropped", "---\n" + old + newV + oldP + newP, hides, "---\n" + old + oldP, true},
		{"line without created_at has zero time", "---\n" + old + bare, hides, "---\n" + old, true},
		{"line without created_at kept when rule keeps zero", "---\n" + old + bare, hidesNew, "---\n" + old + bare, false},
		{"all hidden leaves header", "---\n" + newV + newP, hides, "---\n", true},
		{"missing trailing newline", "---\n" + old + "2.0.0 |created_at:2026-10-05T00:00:00Z", hides, "---\n" + old, true},
		{"empty", "", hides, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := FilterInfo([]byte(tc.in), tc.hides)
			if string(got) != tc.want || changed != tc.wantChanged {
				t.Fatalf("got %q changed=%v, want %q changed=%v", got, changed, tc.want, tc.wantChanged)
			}
		})
	}
}

func TestFilterInfo_PassesVersionWithPlatform(t *testing.T) {
	var seen []string
	FilterInfo([]byte("---\n1.0.0-java |created_at:2026-01-01T00:00:00Z\n"), func(v string, _ time.Time) bool {
		seen = append(seen, v)
		return false
	})
	if len(seen) != 1 || seen[0] != "1.0.0-java" {
		t.Fatalf("seen = %v", seen)
	}
}
