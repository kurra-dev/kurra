package typosquat

import (
	"context"
	"fmt"
)

// Result is one Detect call's outcome — the evidence Checker (gate.go)
// turns into a policy.Verdict, and what an operator sees in logs for
// anything above the clean band.
type Result struct {
	// Score is 0-100 — see Classify's thresholds.
	Score int
	// Candidate is the popular package this name resembles; empty if
	// none of the fast-path checks matched anything.
	Candidate string
	// Distance is the Damerau-Levenshtein distance to Candidate when
	// that's how the match was found, -1 otherwise (a skeleton or
	// bit-squat match has no meaningful "distance").
	Distance int
	// Reasons is human-readable evidence, most-significant first.
	Reasons []string
}

// Detector is the fast-path triage engine: a PopularityIndex plus the
// string/Unicode algorithms in distance.go/keyboard.go/homoglyph.go/
// bitsquat.go, optionally handing off to a RiskScorer for slow-path
// enrichment. The zero value is not usable — build one with NewDetector.
type Detector struct {
	Index  *PopularityIndex
	Scorer RiskScorer // never nil after NewDetector

	// MaxDistance bounds the Damerau-Levenshtein fast path. Default 2,
	// per docs/squatting.md's decision matrix ("flag distance <= 2").
	MaxDistance int
}

// NewDetector builds a Detector over idx, defaulting Scorer to
// NoopRiskScorer and MaxDistance to 2.
func NewDetector(idx *PopularityIndex) *Detector {
	return &Detector{Index: idx, Scorer: NoopRiskScorer{}, MaxDistance: 2}
}

// HasData reports whether the detector has popular names to compare
// ecosystem's packages with. Without them Detect finds nothing for any name.
func (d *Detector) HasData(ecosystem string) bool { return d.Index.Has(ecosystem) }

// Detect runs name through every fast-path check for ecosystem, then
// (only on a fast-path hit) the slow path, returning a combined Result.
// Cheap and side-effect free — safe to call on every request, cache hit
// or miss alike (see docs/squatting.md's request lifecycle section).
func (d *Detector) Detect(ctx context.Context, ecosystem, name string) (Result, error) {
	// Every comparison below is of names as the registry knows them (see
	// Normalize), not as they were typed.
	lower := Normalize(ecosystem, name)
	if lower == "" {
		return Result{Distance: -1}, nil
	}

	// 1. Exact match: this *is* the real package, not a lookalike. The
	// overwhelming majority of requests hit this branch and stop here.
	if d.Index.containsNormalized(ecosystem, lower) {
		return Result{Distance: -1}, nil
	}

	// 2. Homoglyph/leetspeak skeleton collision.
	if cand, ok := d.Index.SkeletonMatch(ecosystem, Skeleton(lower)); ok && cand != lower && !sameFamily(ecosystem, lower, cand) {
		return d.enrich(ctx, ecosystem, lower, Result{
			Score:     90,
			Candidate: cand,
			Distance:  -1,
			Reasons:   []string{fmt.Sprintf("visually/structurally identical to popular package %q after Unicode/leetspeak normalization", cand)},
		})
	}

	// 3. Bit-squatting against same-length popular names. A single-bit flip is
	// an inherently high-confidence, distance-1 structural signal, so it is
	// gated on a plain length floor rather than editsAllowed (which is 0 for
	// names shorter than 5 and so used to skip short bitsquats entirely);
	// 1-2 character names are excluded as noise.
	for _, cand := range d.Index.SameLength(ecosystem, lower) {
		if IsBitSquat(lower, cand) && len(lower) >= 3 && !sameFamily(ecosystem, lower, cand) {
			return d.enrich(ctx, ecosystem, lower, Result{
				Score:     85,
				Candidate: cand,
				Distance:  -1,
				Reasons:   []string{fmt.Sprintf("single-bit-flip variant of popular package %q", cand)},
			})
		}
	}

	// 4. Damerau-Levenshtein against every length-banded candidate.
	best := Result{Distance: d.MaxDistance + 1}
	for _, cand := range d.Index.Candidates(ecosystem, lower, d.MaxDistance) {
		dist := DamerauLevenshtein(lower, cand, d.MaxDistance)
		if dist == 0 || dist > editsAllowed(lower, cand, d.MaxDistance) || sameFamily(ecosystem, lower, cand) {
			continue
		}
		if dist < best.Distance {
			best = Result{Distance: dist, Candidate: cand}
		}
	}
	if best.Candidate == "" {
		return Result{Distance: -1}, nil
	}

	reasons := []string{fmt.Sprintf("%d edit(s) from popular package %q (Damerau-Levenshtein)", best.Distance, best.Candidate)}
	score := distanceScore(best.Distance)
	if adjacent, total := keyboardSubstitutionRatio(lower, best.Candidate); total > 0 && adjacent == total {
		score += 10
		reasons = append(reasons, "differing character(s) are adjacent on a QWERTY keyboard")
	}

	return d.enrich(ctx, ecosystem, lower, Result{
		Score:     capScore(score),
		Candidate: best.Candidate,
		Distance:  best.Distance,
		Reasons:   reasons,
	})
}

// enrich hands a fast-path hit to Scorer for slow-path contextual
// scoring, folding its score/reasons into res. A Scorer error is
// propagated, not swallowed — Checker (gate.go) is what turns that into
// a fail-secure Block verdict, not this method. See docs/squatting.md.
func (d *Detector) enrich(ctx context.Context, ecosystem, requested string, res Result) (Result, error) {
	extra, reasons, err := d.Scorer.Score(ctx, ecosystem, requested, res.Candidate)
	if err != nil {
		return res, fmt.Errorf("typosquat: risk scoring %s/%s: %w", ecosystem, requested, err)
	}
	res.Score = capScore(res.Score + extra)
	res.Reasons = append(res.Reasons, reasons...)
	return res, nil
}

// distanceScore is the fast-path base score for a Damerau-Levenshtein
// hit, before any keyboard-proximity boost or slow-path enrichment —
// closer distance is a stronger signal.
func distanceScore(dist int) int {
	switch dist {
	case 1:
		return 75
	case 2:
		return 45
	default:
		return 20
	}
}

func capScore(s int) int {
	switch {
	case s > 100:
		return 100
	case s < 0:
		return 0
	default:
		return s
	}
}
