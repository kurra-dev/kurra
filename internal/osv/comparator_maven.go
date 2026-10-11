package osv

import (
	"strconv"
	"strings"
)

// mavenComparator approximates Maven's own ComparableVersion ordering:
// dot/hyphen/underscore-separated tokens, each either numeric or a
// qualifier, with a fixed qualifier ranking (alpha < beta < milestone <
// rc < snapshot < release < sp, anything else ranked newest of all and
// tie-broken lexically) and "null-equivalent" trailing tokens (a
// trailing 0, or a trailing release-equivalent qualifier) stripped
// before comparing — the rule that makes "1.0" == "1.0.0" == "1-ga".
//
// This is an approximation, not a byte-for-byte port of Maven's real
// algorithm: the reference implementation splits into a genuinely
// nested list at each hyphen (affecting some qualifier/number
// interaction edge cases this flattens away) and recognizes a slightly
// larger alias set. Good enough to bucket a real advisory range against
// a real cached Maven coordinate's version, not a source of truth for
// exact Maven Central ordering — same "best-effort" posture this repo
// already gives parsePyPIFilename (web/src/app/screens/package-detail/
// format.ts) for a comparable reason.
type mavenComparator struct{}

func (mavenComparator) Compare(a, b string) (int, error) {
	ta, tb := stripTrailingNullTokens(tokenizeMavenVersion(a)), stripTrailingNullTokens(tokenizeMavenVersion(b))
	n := max(len(tb), len(ta))
	for i := range n {
		var pa, pb *mavenToken
		if i < len(ta) {
			pa = &ta[i]
		}
		if i < len(tb) {
			pb = &tb[i]
		}
		if c := compareMavenTokens(pa, pb); c != 0 {
			return c, nil
		}
	}
	return 0, nil
}

type mavenToken struct {
	isNumber bool
	num      int64
	// qual is already alias-normalized (see normalizeMavenQualifier) —
	// "" means release-equivalent (ga/final/release/empty).
	qual string
}

// mavenQualifierOrder is Maven's own fixed qualifier ranking, oldest
// first. A qualifier not in this list ranks newer than every one that
// is (index len(mavenQualifierOrder)) — Maven's rationale: an arbitrary
// suffix most often marks something built after the plain release, not
// a pre-release.
var mavenQualifierOrder = []string{"alpha", "beta", "milestone", "rc", "snapshot", "", "sp"}

func mavenQualifierRank(q string) int {
	for i, k := range mavenQualifierOrder {
		if k == q {
			return i
		}
	}
	return len(mavenQualifierOrder)
}

func normalizeMavenQualifier(q string) string {
	switch strings.ToLower(q) {
	case "a":
		return "alpha"
	case "b":
		return "beta"
	case "m":
		return "milestone"
	case "cr":
		return "rc"
	case "ga", "final", "release", "":
		return ""
	default:
		return strings.ToLower(q)
	}
}

// tokenizeMavenVersion splits v at each '.', '-', '_' (dropped) and at
// every digit/letter boundary within a run (kept, both sides become
// their own token) — e.g. "1.0-beta2" -> ["1","0","beta","2"].
func tokenizeMavenVersion(v string) []mavenToken {
	var raw []string
	var cur strings.Builder
	var curIsDigit bool
	flush := func() {
		if cur.Len() > 0 {
			raw = append(raw, cur.String())
			cur.Reset()
		}
	}
	for i, r := range v {
		if r == '.' || r == '-' || r == '_' {
			flush()
			continue
		}
		isDigit := r >= '0' && r <= '9'
		if i > 0 && cur.Len() > 0 && isDigit != curIsDigit {
			flush()
		}
		curIsDigit = isDigit
		cur.WriteRune(r)
	}
	flush()

	tokens := make([]mavenToken, len(raw))
	for i, s := range raw {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			tokens[i] = mavenToken{isNumber: true, num: n}
		} else {
			tokens[i] = mavenToken{qual: normalizeMavenQualifier(s)}
		}
	}
	return tokens
}

// stripTrailingNullTokens drops trailing tokens equivalent to "not
// there at all" — a numeric 0, or a release-equivalent qualifier — the
// rule behind "1.0.0" == "1" and "1-ga" == "1".
func stripTrailingNullTokens(tokens []mavenToken) []mavenToken {
	for len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		if (last.isNumber && last.num == 0) || (!last.isNumber && last.qual == "") {
			tokens = tokens[:len(tokens)-1]
			continue
		}
		break
	}
	return tokens
}

// compareMavenTokens compares one token position, where either side may
// be nil (the shorter version simply ran out of tokens there). A nil
// compares as the OTHER side's own null-equivalent — a real number
// compares against implicit 0, a real qualifier compares against
// implicit "" (release) — which is what correctly ranks e.g. "1.0-sp1"
// above "1.0" (sp outranks release) while "1.0-alpha" ranks below it
// (alpha is older than release).
func compareMavenTokens(a, b *mavenToken) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -compareMavenTokens(b, nil)
	}
	if b == nil {
		if a.isNumber {
			switch {
			case a.num > 0:
				return 1
			case a.num < 0:
				return -1
			default:
				return 0
			}
		}
		ra := mavenQualifierRank(a.qual)
		rRelease := mavenQualifierRank("")
		switch {
		case ra > rRelease:
			return 1
		case ra < rRelease:
			return -1
		default:
			return 0
		}
	}
	if a.isNumber && b.isNumber {
		switch {
		case a.num < b.num:
			return -1
		case a.num > b.num:
			return 1
		default:
			return 0
		}
	}
	if a.isNumber != b.isNumber {
		// A number directly compared against a real (non-filler)
		// qualifier is always considered newer, regardless of which
		// qualifier — Maven's own IntItem/StringItem cross-compare rule.
		if a.isNumber {
			return 1
		}
		return -1
	}
	ra, rb := mavenQualifierRank(a.qual), mavenQualifierRank(b.qual)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	if ra == len(mavenQualifierOrder) {
		return strings.Compare(a.qual, b.qual)
	}
	return 0
}
