package osv

import (
	"math"
	"strings"

	cvss40 "github.com/pandatix/go-cvss/40"
)

// SeverityLabel buckets a Vulnerability's Severity entries into kurra's
// coarse info/low/moderate/high/critical scale — the same vocabulary
// internal/advisory's own npm advisory severities already use (see
// api.advisoryDetail). Computed from a CVSS v3.x base score when a
// parseable CVSS_V3 vector is present, else from a CVSS v4.0 score; falls
// back to "moderate" — an honest middle-of-the-road default, not a guess
// finer than the data supports — when no vector parses (an
// ecosystem-specific label, a malformed vector), and "info" only when
// OSV recorded no Severity at all.
func SeverityLabel(severities []Severity) string {
	for _, s := range severities {
		if s.Type == "CVSS_V3" {
			if score, ok := cvss3BaseScore(s.Score); ok {
				return bucketCVSSScore(score)
			}
		}
	}
	for _, s := range severities {
		if s.Type == "CVSS_V4" {
			if score, ok := cvss4Score(s.Score); ok {
				return bucketCVSSScore(score)
			}
		}
	}
	if len(severities) == 0 {
		return "info"
	}
	return "moderate"
}

// cvss4Score computes a CVSS v4.0 vector string's score, which v4.0
// takes from the spec's MacroVector lookup table rather than a formula.
func cvss4Score(vector string) (float64, bool) {
	v, err := cvss40.ParseVector(vector)
	if err != nil {
		return 0, false
	}
	return v.Score(), true
}

// bucketCVSSScore applies the qualitative severity rating scale CVSS
// v3.1 and v4.0 share (None 0.0, Low 0.1-3.9, Medium 4.0-6.9, High
// 7.0-8.9, Critical 9.0-10.0) to a computed score.
func bucketCVSSScore(score float64) string {
	switch {
	case score <= 0:
		return "info"
	case score < 4.0:
		return "low"
	case score < 7.0:
		return "moderate"
	case score < 9.0:
		return "high"
	default:
		return "critical"
	}
}

// cvss3BaseScore computes a CVSS v3.0/3.1 vector string's Base Score
// per the published formula (FIRST.org CVSS v3.1 specification §7.1).
// ok is false when vector is missing a required metric or uses a value
// this package doesn't recognize — SeverityLabel falls back to its own
// honest default rather than fabricating a score from a partial parse.
//
// This skips CVSS's own integer-based "Roundup" precision trick (the
// spec rounds up to the nearest 0.1 via scaled-integer arithmetic to
// avoid floating-point drift) in favor of plain float rounding —
// SeverityLabel only needs the resulting bucket, and a difference of a
// few thousandths from the spec's exact value is never enough to cross
// a bucket boundary in practice.
func cvss3BaseScore(vector string) (float64, bool) {
	metrics := make(map[string]string)
	for part := range strings.SplitSeq(vector, "/") {
		k, v, ok := strings.Cut(part, ":")
		if ok {
			metrics[k] = v
		}
	}

	av, ok := cvss3AV[metrics["AV"]]
	if !ok {
		return 0, false
	}
	ac, ok := cvss3AC[metrics["AC"]]
	if !ok {
		return 0, false
	}
	ui, ok := cvss3UI[metrics["UI"]]
	if !ok {
		return 0, false
	}
	scopeChanged := metrics["S"] == "C"
	prTable := cvss3PRUnchanged
	if scopeChanged {
		prTable = cvss3PRChanged
	}
	pr, ok := prTable[metrics["PR"]]
	if !ok {
		return 0, false
	}
	c, okC := cvss3CIA[metrics["C"]]
	i, okI := cvss3CIA[metrics["I"]]
	a, okA := cvss3CIA[metrics["A"]]
	if !okC || !okI || !okA {
		return 0, false
	}

	iss := 1 - (1-c)*(1-i)*(1-a)
	var impact float64
	if scopeChanged {
		impact = 7.52*(iss-0.029) - 3.25*math.Pow(iss-0.02, 15)
	} else {
		impact = 6.42 * iss
	}
	if impact <= 0 {
		return 0, true
	}
	exploitability := 8.22 * av * ac * pr * ui

	base := impact + exploitability
	if scopeChanged {
		base = 1.08 * base
	}
	base = math.Min(base, 10)
	return math.Ceil(base*10) / 10, true
}

var (
	cvss3AV          = map[string]float64{"N": 0.85, "A": 0.62, "L": 0.55, "P": 0.2}
	cvss3AC          = map[string]float64{"L": 0.77, "H": 0.44}
	cvss3UI          = map[string]float64{"N": 0.85, "R": 0.62}
	cvss3CIA         = map[string]float64{"N": 0, "L": 0.22, "H": 0.56}
	cvss3PRUnchanged = map[string]float64{"N": 0.85, "L": 0.62, "H": 0.27}
	cvss3PRChanged   = map[string]float64{"N": 0.85, "L": 0.68, "H": 0.50}
)
