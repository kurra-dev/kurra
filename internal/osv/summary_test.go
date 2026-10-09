package osv

import "testing"

func TestSummaryOrDefault(t *testing.T) {
	for in, want := range map[string]string{
		"":                    NoSummary,
		"  \n":                NoSummary,
		"Prototype pollution": "Prototype pollution",
	} {
		if got := SummaryOrDefault(in); got != want {
			t.Errorf("SummaryOrDefault(%q) = %q, want %q", in, got, want)
		}
	}
}
