package typosquat

import (
	"context"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// DefaultTimeout bounds a Checker.Check call when Checker.Timeout is
// unset. The fast path alone is microseconds; this exists for when a
// real, I/O-bound RiskScorer is plugged in later.
const DefaultTimeout = 75 * time.Millisecond

// Checker adapts Detector into the shape internal/cache.ReputationChecker
// expects: Check(ctx, principal, art) (policy.Verdict, error). Deliberately
// structural rather than importing internal/cache — this package has no
// reason to know about storage or upstream fetching, only about the
// artifact name it's asked to judge.
type Checker struct {
	Detector *Detector

	// Timeout bounds the whole Check call. Exceeding it is treated as a
	// detection-engine error, i.e. fail-secure Block — see
	// docs/squatting.md's "Fail-secure is a deliberate deviation" section.
	// Zero means DefaultTimeout.
	Timeout time.Duration
}

// NewChecker builds a Checker over det with the default timeout.
func NewChecker(det *Detector) *Checker {
	return &Checker{Detector: det}
}

// HasReputationData implements internal/cache.ReputationCoverage: whether
// there are popular names to compare ecosystem's packages with. Check answers
// Allow for an ecosystem without them, which is not a judgement of the name.
func (c *Checker) HasReputationData(ecosystem string) bool {
	return c.Detector.HasData(ecosystem)
}

// Check implements the ReputationChecker shape internal/cache.Gateway.
// Reputation expects.
//
// A Detector/RiskScorer error, or Timeout elapsing first, is returned as an
// error — the caller (cache.Gateway.checkReputation, or internal/api's
// checkReputationGate) is what turns that into a Block verdict; this method
// never manufactures one of its own for an engine failure, so both callers
// see the same underlying error and can log/handle it however fits their
// layer.
func (c *Checker) Check(ctx context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := c.Detector.Detect(ctx, art.Ecosystem, art.Name)
	if err != nil {
		return policy.Verdict{}, fmt.Errorf("typosquat: detect %s/%s: %w", art.Ecosystem, art.Name, err)
	}
	if err := ctx.Err(); err != nil {
		return policy.Verdict{}, fmt.Errorf("typosquat: detect %s/%s: %w", art.Ecosystem, art.Name, err)
	}
	return policy.Verdict{Decision: Classify(res.Score), Reasons: res.Reasons}, nil
}
