package typosquat

import "strings"

// DamerauLevenshtein computes the optimal-string-alignment (OSA)
// Damerau-Levenshtein distance between a and b: insertions, deletions,
// substitutions, and adjacent transpositions each cost 1 (a transposed
// pair is not eligible for a further edit afterward — the unrestricted
// variant allows that, at meaningfully more implementation and runtime
// cost, for a case real-world typosquats essentially never need). Both
// strings are compared case-insensitively.
//
// maxDistance bounds the work: a length-difference greater than
// maxDistance, or a computed row whose minimum already exceeds it,
// short-circuits to maxDistance+1 rather than finishing the full
// O(len(a)*len(b)) table — the fast path only ever asks "is this
// <= 2", never the exact value beyond that, so a request compared
// against a long, unrelated candidate stays cheap.
func DamerauLevenshtein(a, b string, maxDistance int) int {
	ar, br := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	la, lb := len(ar), len(br)
	if abs(la-lb) > maxDistance {
		return maxDistance + 1
	}
	if la == 0 {
		return min(lb, maxDistance+1)
	}
	if lb == 0 {
		return min(la, maxDistance+1)
	}

	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
	}
	for i := 0; i <= la; i++ {
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}

	for i := 1; i <= la; i++ {
		rowMin := d[i][0]
		for j := 1; j <= lb; j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			v := min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ar[i-1] == br[j-2] && ar[i-2] == br[j-1] {
				v = min(v, d[i-2][j-2]+1) // transposition always costs 1, unlike the substitution above
			}
			d[i][j] = v
			if v < rowMin {
				rowMin = v
			}
		}
		if rowMin > maxDistance {
			return maxDistance + 1
		}
	}
	return min(d[la][lb], maxDistance+1)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
