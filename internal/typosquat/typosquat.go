// Package typosquat implements kurra's in-process typo-squatting and
// name-abuse detection for package requests — see docs/squatting.md for
// the full design and why it lives as its own package rather than inside
// internal/cache.
//
// Three layers, each independently testable:
//
//   - Fast-path triage (Detector, backed by PopularityIndex): pure
//     string/Unicode analysis against an in-memory index of known-
//     popular package names. No I/O, runs on every request.
//   - Slow-path enrichment (RiskScorer): optional metadata-based scoring
//     for names the fast path already flagged as suspiciously similar
//     to (but not identical to) a popular package. NoopRiskScorer, the
//     shipped default, adds nothing — see docs/squatting.md's "Slow
//     path" section for what a real implementation needs.
//   - Policy mapping (Classify): turns a 0-100 Result.Score into an
//     internal/policy.Decision using the fixed thresholds docs/squatting.md
//     specifies.
//
// Checker (gate.go) wires all three into the shape
// internal/cache.ReputationChecker expects.
package typosquat
