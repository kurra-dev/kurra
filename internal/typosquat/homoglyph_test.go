package typosquat

import "testing"

func TestSkeleton(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"plain lowercase unchanged", "requests", "requests"},
		{"uppercase folds to lowercase", "Requests", "requests"},
		{"leetspeak digit-for-letter", "p0wer-shell", "powershell"}, // '0'->'o', hyphen stripped
		{"separators stripped", "cross-env", "crossenv"},
		{"underscore and dot stripped", "left_pad.js", "leftpadjs"},
		// Cyrillic 'а' (U+0430) replacing the Latin 'a' in "apple" — a
		// single-character mixed-script impersonation, the realistic
		// shape a real attack takes (swap one letter, not the whole word).
		{"single cyrillic homoglyph", "аpple", "apple"},
		// А full run of mapped Cyrillic confusables: с(U+0441)->c,
		// о(U+043E)->o, р(U+0440)->p, е(U+0435)->e.
		{"multiple cyrillic homoglyphs", "соре", "cope"},
		{"fullwidth latin", "ａｂｃ", "abc"}, // ａｂｃ
		// Newly folded non-ASCII confusables (source runes all > 0x7F, so
		// no pure-ASCII name's skeleton can change): Greek nu/tau/mu,
		// Cyrillic em/te/ve, more fullwidth, and a Latin IPA script-g.
		{"greek nu/tau", "νiτe", "vite"},
		{"greek mu", "μtil", "util"},
		{"cyrillic em/te/ve", "мтв", "mtb"},
		{"fullwidth completed", "ｆｇ", "fg"},
		{"latin script g", "ɡrunt", "grunt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Skeleton(tc.input)
			if got != tc.want {
				t.Errorf("Skeleton(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSkeleton_UnmappedRuneDoesNotCollide(t *testing.T) {
	// Sanity check: a non-confusable non-ASCII rune must NOT be silently
	// dropped or folded into matching an unrelated ASCII name — that
	// would be a false positive on every unrelated Unicode package name.
	latin := "power"
	unrelated := "pжwer" // Cyrillic 'ж' (U+0436) has no ASCII lookalike/mapping
	if Skeleton(latin) == Skeleton(unrelated) {
		t.Errorf("unmapped rune should not collide: Skeleton(%q) == Skeleton(%q)", latin, unrelated)
	}
}
