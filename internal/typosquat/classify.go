package typosquat

import "github.com/kurra-dev/kurra/internal/policy"

// Score thresholds from docs/squatting.md's decision matrix. Exported so
// a caller building its own policy.Verdict — or a test — doesn't have
// to duplicate or guess at them.
const (
	// SuspiciousThreshold is the lowest score classified as at least
	// Suspicious (policy.Warn: served with a warning).
	SuspiciousThreshold = 30
	// MaliciousThreshold is the lowest score classified as Malicious
	// (policy.Block) — the spec's "> 65" expressed as the first integer
	// score that satisfies it.
	MaliciousThreshold = 66
)

// Classify maps a 0-100 Result.Score onto a policy.Decision: Malicious
// blocks, Suspicious is served with a warning (policy.Warn), anything lower
// is allowed.
func Classify(score int) policy.Decision {
	switch {
	case score >= MaliciousThreshold:
		return policy.Block
	case score >= SuspiciousThreshold:
		return policy.Warn
	default:
		return policy.Allow
	}
}
