package cargo

import (
	"testing"
	"time"
)

func TestFilterIndex(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	hides := func(v string, at time.Time) bool { return at.IsZero() || at.After(cutoff) }

	old := `{"name":"x","vers":"1.0.0","pubtime":"2026-09-01T00:00:00Z"}`
	newer := `{"name":"x","vers":"2.0.0","pubtime":"2026-10-05T00:00:00Z"}`
	noTime := `{"name":"x","vers":"3.0.0"}`
	garbled := `{"name":"x","vers":`
	notEntry := `{"name":"x"}`

	tests := []struct {
		name    string
		in      string
		want    string
		changed bool
	}{
		{"some hidden", old + "\n" + newer + "\n", old + "\n", true},
		{"none hidden is identical", old + "\n" + old + "\n", old + "\n" + old + "\n", false},
		{"garbled and non-entry lines kept", old + "\n" + garbled + "\n" + newer + "\n" + notEntry + "\n", old + "\n" + garbled + "\n" + notEntry + "\n", true},
		{"line without pubtime goes to the rule", old + "\n" + noTime + "\n", old + "\n", true},
		{"all hidden", newer + "\n" + noTime + "\n", "", true},
		{"no trailing newline kept", old + "\n" + newer, old, true},
		{"blank lines kept", old + "\n\n" + newer + "\n", old + "\n\n", true},
		{"empty body", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := FilterIndex([]byte(tc.in), hides)
			if string(got) != tc.want || changed != tc.changed {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, changed, tc.want, tc.changed)
			}
		})
	}
}

func TestFilterIndex_PassesPubtimeToTheRule(t *testing.T) {
	want := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	var gotV string
	var gotAt time.Time
	FilterIndex([]byte(`{"vers":"1.2.3","pubtime":"2026-09-01T12:00:00Z"}`+"\n"), func(v string, at time.Time) bool {
		gotV, gotAt = v, at
		return false
	})
	if gotV != "1.2.3" || !gotAt.Equal(want) {
		t.Fatalf("rule saw (%q, %v)", gotV, gotAt)
	}
}
