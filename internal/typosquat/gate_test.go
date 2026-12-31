package typosquat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestChecker_Check_Allow(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"pypi": {"requests"}})
	c := NewChecker(NewDetector(idx))
	verdict, err := c.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: "pypi", Name: "requests"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Errorf("expected Allow, got %v", verdict.Decision)
	}
}

func TestChecker_Check_BlocksMalicious(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"pypi": {"requests"}})
	c := NewChecker(NewDetector(idx))
	verdict, err := c.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: "pypi", Name: "reqeusts"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Block {
		t.Errorf("expected Block for a distance-1 typosquat, got %v (%v)", verdict.Decision, verdict.Reasons)
	}
}

// slowScorer blocks until ctx is done, then reports ctx's own error —
// simulating an enrichment call that never completes in time.
type slowScorer struct{}

func (slowScorer) Score(ctx context.Context, _, _, _ string) (int, []string, error) {
	<-ctx.Done()
	return 0, nil, ctx.Err()
}

// TestChecker_Check_FailSecureOnTimeout is the core fail-secure
// requirement: a detection-engine call that doesn't finish within
// Checker.Timeout must not silently allow the request through.
func TestChecker_Check_FailSecureOnTimeout(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"pypi": {"requests"}})
	det := NewDetector(idx)
	det.Scorer = slowScorer{}
	c := &Checker{Detector: det, Timeout: 10 * time.Millisecond}

	// A near-miss so Detect actually reaches the (slow) enrichment step.
	verdict, err := c.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: "pypi", Name: "reqeusts"})
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
	if verdict.Decision != policy.Allow {
		t.Errorf("Check should not itself manufacture a decision on error, got %v", verdict.Decision)
	}
	// The caller (cache.Gateway.checkReputation / api.checkReputationGate)
	// is what turns this error into a Block — verified in their own
	// package's tests; this test only asserts the error surfaces at all.
}

// errDetectScorer always errors immediately (no timeout involved) — the
// plain "engine errored out" half of the fail-secure requirement.
type errDetectScorer struct{}

func (errDetectScorer) Score(context.Context, string, string, string) (int, []string, error) {
	return 0, nil, errors.New("boom")
}

func TestChecker_Check_FailSecureOnEngineError(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"pypi": {"requests"}})
	det := NewDetector(idx)
	det.Scorer = errDetectScorer{}
	c := NewChecker(det)

	_, err := c.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: "pypi", Name: "reqeusts"})
	if err == nil {
		t.Fatal("expected the RiskScorer error to surface")
	}
}

func TestChecker_Check_DefaultTimeoutApplied(t *testing.T) {
	c := NewChecker(NewDetector(NewPopularityIndex(nil)))
	if c.Timeout != 0 {
		t.Fatal("test setup assumption broken")
	}
	// Just exercise the zero-Timeout path end-to-end without a real
	// deadline race — DefaultTimeout is generous enough that a clean
	// NoopRiskScorer run always finishes well within it.
	verdict, err := c.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: "npm", Name: "anything"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Errorf("expected Allow for an empty index, got %v", verdict.Decision)
	}
}
