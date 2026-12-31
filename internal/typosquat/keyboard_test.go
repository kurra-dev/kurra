package typosquat

import "testing"

func TestIsKeyboardAdjacent(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"q", "w", true},
		{"w", "q", true}, // symmetric
		{"a", "s", true},
		{"z", "x", true},
		{"q", "a", true},  // vertical neighbor
		{"e", "3", true},  // vertical neighbor
		{"q", "p", false}, // opposite ends of the same row
		{"a", "l", false},
		{"z", "m", false},
		{"a", "a", false}, // identical is not "adjacent"
	}
	for _, tc := range cases {
		got := IsKeyboardAdjacent([]rune(tc.a)[0], []rune(tc.b)[0])
		if got != tc.want {
			t.Errorf("IsKeyboardAdjacent(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestIsKeyboardAdjacent_CaseInsensitive(t *testing.T) {
	if !IsKeyboardAdjacent('Q', 'w') {
		t.Error("expected Q/w to be adjacent regardless of case")
	}
}

func TestKeyboardSubstitutionRatio(t *testing.T) {
	adj, total := keyboardSubstitutionRatio("poqershell", "powershell")
	if total != 1 || adj != 1 {
		t.Errorf("got adjacent=%d total=%d, want 1/1", adj, total)
	}

	// 'w' and 'x' are not adjacent on QWERTY.
	adj, total = keyboardSubstitutionRatio("poxershell", "powershell")
	if total != 1 || adj != 0 {
		t.Errorf("got adjacent=%d total=%d, want 0/1", adj, total)
	}

	// Unequal length is meaningless, not an error.
	adj, total = keyboardSubstitutionRatio("short", "muchlonger")
	if adj != 0 || total != 0 {
		t.Errorf("got adjacent=%d total=%d, want 0/0 for unequal length", adj, total)
	}
}
