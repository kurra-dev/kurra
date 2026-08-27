// Package policy turns scan.Report findings into an enforceable decision.
// This is where compliance rules live: license allow/deny lists,
// vulnerability severity thresholds, and org-specific supply-chain rules.
// Evaluator implementations are expected to be swappable per-tenant (e.g. a
// future OPA/Rego-backed Evaluator) without changing callers.
package policy

import (
	"context"

	"github.com/therealgambo/cachegate/internal/scan"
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

// SeverityThreshold is a baseline Evaluator that blocks on any finding at or
// above MaxSeverity. It exists as the default policy and as a reference for
// more elaborate Evaluator implementations (per-tenant rules, license
// allow-lists, an AI-assisted risk model in internal/ai, etc.).
type SeverityThreshold struct {
	MaxSeverity scan.Severity
}

// Evaluate implements Evaluator.
func (p SeverityThreshold) Evaluate(ctx context.Context, report scan.Report) (Verdict, error) {
	v := Verdict{Decision: Allow}
	for _, f := range report.Findings {
		if f.Severity > p.MaxSeverity {
			v.Decision = Block
			v.Reasons = append(v.Reasons, f.Summary)
		}
	}
	return v, nil
}

var _ Evaluator = SeverityThreshold{}
