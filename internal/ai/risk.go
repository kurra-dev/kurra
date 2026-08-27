// Package ai defines RiskScorer, an AI-derived contributor to
// scan.Report. Interface only — no model integration yet.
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

// RiskScorer produces an AI-assisted risk assessment for an artifact.
type RiskScorer interface {
	Score(ctx context.Context, a registry.Artifact) (RiskScore, error)
}
