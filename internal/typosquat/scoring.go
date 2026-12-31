package typosquat

import "context"

// RiskScorer is the slow-path contextual enrichment layer — see
// docs/squatting.md's "Slow path" section. It only ever runs for a name
// the fast path has already found suspiciously close to (but not
// identical to) a popular package; Detector gates the call, so an
// implementation never needs its own popularity check.
type RiskScorer interface {
	// Score returns an additional 0-100 contextual risk score for
	// requested — which the fast path found suspiciously similar to
	// candidate, a known-popular package in the same ecosystem — plus
	// any human-readable reasons contributing to it (popularity delta,
	// package age, author reputation, publish velocity, ...). An error
	// means the score could not be computed at all; Detector.enrich
	// propagates it rather than treating it as "no additional signal",
	// so the caller (typosquat.Checker) can apply the fail-secure
	// posture docs/squatting.md requires.
	Score(ctx context.Context, ecosystem, requested, candidate string) (score int, reasons []string, err error)
}

// NoopRiskScorer adds no contextual signal — kurra's shipped default,
// since no real download-count/package-age/author-reputation data
// source is wired yet (see docs/squatting.md). The fast path alone
// already catches every classic vector this package's tests cover;
// NoopRiskScorer just means the final score is exactly the fast-path
// score, never boosted further.
type NoopRiskScorer struct{}

// Score implements RiskScorer.
func (NoopRiskScorer) Score(_ context.Context, _, _, _ string) (int, []string, error) {
	return 0, nil, nil
}

var _ RiskScorer = NoopRiskScorer{}
