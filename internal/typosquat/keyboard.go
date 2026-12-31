package typosquat

// qwertyRows models a standard QWERTY layout as rows of adjacent keys.
// A second table (AZERTY, Dvorak, ...) is a same-shaped addition away if
// a customer ever needs one — not built, since kurra has no signal about
// a requester's physical keyboard layout to pick one with. See
// docs/squatting.md.
var qwertyRows = []string{
	"`1234567890-=",
	"qwertyuiop[]\\",
	"asdfghjkl;'",
	"zxcvbnm,./",
}

// keyboardAdjacency maps each lowercase rune to the set of runes
// adjacent to it on qwertyRows: its immediate left/right neighbors on
// the same row, plus the up-to-three nearest keys on the row above (the
// relationship is symmetric, so "above" for one key is "below" for the
// other — no separate below-pass is needed).
var keyboardAdjacency = buildKeyboardAdjacency()

func buildKeyboardAdjacency() map[rune]map[rune]bool {
	adj := make(map[rune]map[rune]bool)
	add := func(a, b rune) {
		if a == b {
			return
		}
		if adj[a] == nil {
			adj[a] = make(map[rune]bool)
		}
		adj[a][b] = true
		if adj[b] == nil {
			adj[b] = make(map[rune]bool)
		}
		adj[b][a] = true
	}
	rows := make([][]rune, len(qwertyRows))
	for i, row := range qwertyRows {
		rows[i] = []rune(row)
	}
	for r, row := range rows {
		for i, c := range row {
			if i > 0 {
				add(c, row[i-1])
			}
			if i+1 < len(row) {
				add(c, row[i+1])
			}
			if r > 0 {
				above := rows[r-1]
				for _, off := range []int{-1, 0, 1} {
					j := i + off
					if j >= 0 && j < len(above) {
						add(c, above[j])
					}
				}
			}
		}
	}
	return adj
}

// IsKeyboardAdjacent reports whether a and b are adjacent keys on a
// standard QWERTY layout (case-insensitive; equal runes are never
// "adjacent" to themselves).
func IsKeyboardAdjacent(a, b rune) bool {
	a, b = toLowerASCII(a), toLowerASCII(b)
	return keyboardAdjacency[a][b]
}

func toLowerASCII(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

// keyboardSubstitutionRatio compares two equal-length strings position
// by position and reports how many of the mismatched positions are a
// keyboard-adjacent substitution, out of how many positions mismatch at
// all. Returns (0, 0) — not an error — for unequal-length input, since
// that's meaningless for this check rather than invalid.
func keyboardSubstitutionRatio(a, b string) (adjacent, total int) {
	ar, br := []rune(a), []rune(b)
	if len(ar) != len(br) {
		return 0, 0
	}
	for i := range ar {
		if ar[i] == br[i] {
			continue
		}
		total++
		if IsKeyboardAdjacent(ar[i], br[i]) {
			adjacent++
		}
	}
	return adjacent, total
}
