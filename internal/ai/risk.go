// Package ai provides AI-assisted risk assessment for artifacts, feeding
// into policy.Evaluator alongside conventional scan.Scanner findings. This
// is where things like natural-language policy queries, anomalous-release
// detection (e.g. a maintainer account publishing an unusual version, a
// sudden change in an artifact's dependency graph), and typosquat scoring
// belong.
//
// Only the interface exists so far; there is no model integration yet.
package ai

import (
	"context"

	"github.com/therealgambo/cachegate/internal/registry"
)

// RiskScore is an AI-derived risk assessment for a single artifact, in the
// range [0, 1] where 1 is highest risk.
type RiskScore struct {
	Score     float64
	Rationale string
}

// RiskScorer produces an AI-assisted risk assessment for an artifact. It is
// intended to run alongside scan.Scanner and contribute its output to
// scan.Report as an additional Finding (see scan.Finding.Source == "ai-risk").
type RiskScorer interface {
	Score(ctx context.Context, a registry.Artifact) (RiskScore, error)
}
