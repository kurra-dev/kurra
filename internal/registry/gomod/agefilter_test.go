package gomod

import (
	"testing"
	"time"
)

func TestFilterList(t *testing.T) {
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cut := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	times := map[string]time.Time{"v1.0.0": old, "v1.1.0": old, "v2.0.0": cut.Add(time.Hour)}
	hides := func(_ string, at time.Time) bool { return at.IsZero() || at.After(cut) }

	tests := []struct {
		name        string
		in, want    string
		wantChanged bool
	}{
		{"nothing hidden", "v1.0.0\nv1.1.0\n", "v1.0.0\nv1.1.0\n", false},
		{"newest hidden keeps order", "v1.0.0\nv1.1.0\nv2.0.0\n", "v1.0.0\nv1.1.0\n", true},
		{"middle hidden, no trailing newline", "v1.0.0\nv2.0.0\nv1.1.0", "v1.0.0\nv1.1.0", true},
		{"unknown time hidden, blank lines dropped", "v1.0.0\n\nv9.9.9\n", "v1.0.0\n", true},
		{"all hidden", "v2.0.0\nv9.9.9\n", "", true},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := FilterList([]byte(tc.in), hides, times)
			if string(got) != tc.want || changed != tc.wantChanged {
				t.Fatalf("got %q changed=%v, want %q changed=%v", got, changed, tc.want, tc.wantChanged)
			}
		})
	}
}

func TestLatestInfo(t *testing.T) {
	v, at, ok := LatestInfo([]byte(`{"Version":"v1.2.3","Time":"2026-01-02T03:04:05Z"}`))
	if !ok || v != "v1.2.3" || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("got %q %v %v", v, at, ok)
	}
	v, at, ok = LatestInfo([]byte(`{"Version":"v1.2.3"}`))
	if !ok || v != "v1.2.3" || !at.IsZero() {
		t.Fatalf("no time: got %q %v %v", v, at, ok)
	}
	for _, bad := range []string{``, `not json`, `{}`, `{"Version":"v1","Time":"nope"}`} {
		if _, _, ok := LatestInfo([]byte(bad)); ok {
			t.Fatalf("%q must not parse", bad)
		}
	}
}

func TestListVersions(t *testing.T) {
	got := ListVersions([]byte("v1.0.0\n\n v1.1.0 \n"))
	if len(got) != 2 || got[0] != "v1.0.0" || got[1] != "v1.1.0" {
		t.Fatalf("got %q", got)
	}
}
