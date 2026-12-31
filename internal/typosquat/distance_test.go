package typosquat

import "testing"

func TestDamerauLevenshtein(t *testing.T) {
	cases := []struct {
		name        string
		a, b        string
		maxDistance int
		want        int
	}{
		{"identical", "requests", "requests", 5, 0},
		{"case insensitive", "Requests", "requests", 5, 0},
		{"adjacent transposition", "reqeusts", "requests", 5, 1},
		{"single substitution", "poqershell", "powershell", 5, 1},
		{"single insertion", "requestss", "requests", 5, 1},
		{"single deletion", "request", "requests", 5, 1},
		{"two edits", "reqeust", "requests", 5, 2},
		{"unrelated short strings", "cat", "dog", 5, 3},
		{"bounded: exceeds maxDistance", "completely-different-name", "requests", 2, 3},
		{"empty vs non-empty", "", "abc", 5, 3},
		{"both empty", "", "", 5, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DamerauLevenshtein(tc.a, tc.b, tc.maxDistance)
			if got != tc.want {
				t.Errorf("DamerauLevenshtein(%q, %q, %d) = %d, want %d", tc.a, tc.b, tc.maxDistance, got, tc.want)
			}
		})
	}
}

func TestDamerauLevenshtein_BoundReturnsMaxPlusOne(t *testing.T) {
	// A length difference alone larger than maxDistance must short-circuit
	// without even attempting the DP table.
	got := DamerauLevenshtein("a", "abcd", 2)
	if got != 3 {
		t.Errorf("got %d, want 3 (maxDistance+1)", got)
	}
}
