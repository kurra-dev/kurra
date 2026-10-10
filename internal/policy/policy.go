// Package policy turns scan.Report findings into an enforceable decision.
package policy

import (
	"context"
	"slices"

	"github.com/kurra-dev/kurra/internal/scan"
)

// Decision is the outcome of evaluating a scan.Report against a policy.
type Decision int

const (
	// Allow means the artifact may be cached and served.
	Allow Decision = iota
	// Warn means the artifact is served, flagged as suspicious; only a gate
	// that cannot be certain (name reputation) gives it.
	Warn
	// Block means the artifact must not be cached or served.
	Block
)

func (d Decision) String() string {
	switch d {
	case Allow:
		return "allow"
	case Warn:
		return "warn"
	case Block:
		return "block"
	default:
		return "unknown"
	}
}

// SourceManual/SourceAutomated/SourceAllow are the three values
// cache.BlocklistChecker's manual/automated composition sets on
// Verdict.Source — see its doc. Not an enum other Evaluators are
// expected to reuse; just the shared vocabulary for this one composition
// point.
const (
	SourceManual    = "manual"
	SourceAutomated = "automated"
	SourceAllow     = "allow"
)

// Verdict is the result of evaluating a policy, including why.
type Verdict struct {
	Decision Decision
	Reasons  []string
	// Source is a free-text, caller-defined label for what produced this
	// Verdict — e.g. cache.BlocklistChecker composing a manual override
	// with an automated checker sets "manual"/"automated"/"allow" so a
	// caller can tell "there's a real override row to clear" apart from
	// "an automated system decided this" apart from "nothing evaluated
	// this at all" (see internal/api's governanceStatus.Source and
	// the security advisories UI design's open question 3). Optional;
	// "" means the caller didn't set one — every Evaluator/Checker other
	// than that composition leaves it unset.
	Source string
	// Gates names the checks that produced a non-allow Decision (the Gate*
	// constants), so a refusal can be attributed and indexed. Empty when
	// the checker did not say.
	Gates []string
	// References identifies what a check matched, such as advisory ids.
	References []string
}

// Gate names, recorded with a refused artifact.
const (
	GateGovernance          = "governance"
	GateAdvisory            = "advisory"
	GateAdvisoryUnavailable = "advisory_unavailable"
	GateLicense             = "license"
	GateReputation          = "reputation"
	GateMinAge              = "min_age"
	GateSignature           = "signature"
	GateAttestation         = "attestation"
	GateScan                = "scan"
)

// Gates lists every gate name. It is the single list the blocked-artifact
// index and the API validate against; the database holds the value as free
// text, so adding a gate is a constant and an entry here, not a migration.
var Gates = []string{
	GateGovernance, GateAdvisory, GateAdvisoryUnavailable, GateLicense, GateReputation,
	GateMinAge, GateSignature, GateAttestation, GateScan,
}

// ValidGate reports whether g is one of Gates.
func ValidGate(g string) bool { return slices.Contains(Gates, g) }

// Evaluator decides what to do with an artifact given its scan findings.
type Evaluator interface {
	Evaluate(ctx context.Context, report scan.Report) (Verdict, error)
}

// SeverityThreshold is a baseline Evaluator that blocks on any finding at
// or above BlockSeverity and allows everything else.
type SeverityThreshold struct {
	BlockSeverity scan.Severity
}

// Blocks reports whether a finding of severity s is blocked.
func (p SeverityThreshold) Blocks(s scan.Severity) bool { return s >= p.BlockSeverity }

// Evaluate implements Evaluator: Block when any finding is blocked, with the
// blocked findings' summaries as reasons; otherwise Allow.
func (p SeverityThreshold) Evaluate(ctx context.Context, report scan.Report) (Verdict, error) {
	v := Verdict{Decision: Allow}
	for _, f := range report.Findings {
		if p.Blocks(f.Severity) {
			v.Decision = Block
			v.Reasons = append(v.Reasons, f.Summary)
		}
	}
	return v, nil
}

var _ Evaluator = SeverityThreshold{}
