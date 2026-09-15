// Package policy turns scan.Report findings into an enforceable decision.
package policy

import (
	"context"

	"github.com/kurra-dev/kurra/internal/scan"
)

// Decision is the outcome of evaluating a scan.Report against a policy.
type Decision int

const (
	// Allow means the artifact may be cached and served.
	Allow Decision = iota
	// Quarantine means the artifact is held pending manual review; it is
	// not served to consumers but is retained for audit.
	Quarantine
	// Block means the artifact must not be cached or served.
	Block
)

func (d Decision) String() string {
	switch d {
	case Allow:
		return "allow"
	case Quarantine:
		return "quarantine"
	case Block:
		return "block"
	default:
		return "unknown"
	}
}

// Verdict is the result of evaluating a policy, including why.
type Verdict struct {
	Decision Decision
	Reasons  []string
}

// Evaluator decides what to do with an artifact given its scan findings.
type Evaluator interface {
	Evaluate(ctx context.Context, report scan.Report) (Verdict, error)
}

// SeverityThreshold is a baseline Evaluator that blocks on any finding
// above MaxSeverity, and — when QuarantineSeverity is set — quarantines
// any finding at or above QuarantineSeverity but at or below MaxSeverity,
// rather than silently allowing it. QuarantineSeverity nil reproduces the
// exact old Block-only behavior.
type SeverityThreshold struct {
	MaxSeverity        scan.Severity
	QuarantineSeverity *scan.Severity // optional; nil = no quarantine tier
}

// Evaluate implements Evaluator. It returns the most severe decision
// across all findings (Block beats Quarantine beats Allow), with Reasons
// accumulated from only the findings that produced that decision.
func (p SeverityThreshold) Evaluate(ctx context.Context, report scan.Report) (Verdict, error) {
	v := Verdict{Decision: Allow}
	for _, f := range report.Findings {
		var d Decision
		switch {
		case f.Severity > p.MaxSeverity:
			d = Block
		case p.QuarantineSeverity != nil && f.Severity >= *p.QuarantineSeverity:
			d = Quarantine
		default:
			continue
		}
		switch {
		case d > v.Decision:
			v.Decision = d
			v.Reasons = []string{f.Summary}
		case d == v.Decision:
			v.Reasons = append(v.Reasons, f.Summary)
		}
	}
	return v, nil
}

var _ Evaluator = SeverityThreshold{}
