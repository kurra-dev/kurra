//go:build enterprise

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fakeGovernanceStore is a minimal artifactgovernance.Store double —
// only GetOverride is exercised by compositeBlocklistChecker.Check, so
// every other method panics on use if a test accidentally reaches it.
type fakeGovernanceStore struct {
	override artifactgovernance.Override
	found    bool
	err      error
}

func (f *fakeGovernanceStore) SetOverride(ctx context.Context, tenantID string, o artifactgovernance.Override) (artifactgovernance.Override, error) {
	panic("not used by compositeBlocklistChecker")
}
func (f *fakeGovernanceStore) ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error {
	panic("not used by compositeBlocklistChecker")
}
func (f *fakeGovernanceStore) ListOverrides(ctx context.Context, tenantID string) ([]artifactgovernance.Override, error) {
	panic("not used by compositeBlocklistChecker")
}
func (f *fakeGovernanceStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	return f.override, f.found, f.err
}

var _ artifactgovernance.Store = (*fakeGovernanceStore)(nil)

// spyAutoChecker is a cache.BlocklistChecker double that records whether
// it was called and returns a fixed verdict.
type spyAutoChecker struct {
	called  bool
	verdict policy.Verdict
	err     error
}

func (s *spyAutoChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	s.called = true
	return s.verdict, s.err
}

func testArtifact() registry.Artifact {
	return registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"}
}

func testPrincipal() auth.Principal {
	return auth.Principal{TenantID: "t1"}
}

func TestCompositeBlocklistChecker_ManualOverrideWins(t *testing.T) {
	for _, decision := range []policy.Decision{policy.Allow, policy.Block, policy.Quarantine} {
		t.Run(decision.String(), func(t *testing.T) {
			store := &fakeGovernanceStore{
				found:    true,
				override: artifactgovernance.Override{Decision: decision, Reason: "manual decision"},
			}
			auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block}} // deliberately opposite, to prove it's never consulted
			checker := &compositeBlocklistChecker{manualStore: store, auto: auto}

			verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if verdict.Decision != decision {
				t.Fatalf("expected manual override decision %v, got %v", decision, verdict.Decision)
			}
			if len(verdict.Reasons) != 1 || verdict.Reasons[0] != "manual decision" {
				t.Fatalf("expected the override's reason to be surfaced, got %+v", verdict.Reasons)
			}
			if verdict.Source != policy.SourceManual {
				t.Fatalf("Source = %q, want %q — a real override row exists to Clear", verdict.Source, policy.SourceManual)
			}
			if auto.called {
				t.Fatalf("expected auto checker to never be consulted when a manual override is found")
			}
		})
	}
}

func TestCompositeBlocklistChecker_NoOverrideFallsThroughToAuto(t *testing.T) {
	store := &fakeGovernanceStore{found: false}
	auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Quarantine, Reasons: []string{"automated"}}}
	checker := &compositeBlocklistChecker{manualStore: store, auto: auto}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !auto.called {
		t.Fatalf("expected auto checker to be consulted when no manual override is found")
	}
	if verdict.Decision != policy.Quarantine || len(verdict.Reasons) != 1 || verdict.Reasons[0] != "automated" {
		t.Fatalf("expected auto checker's verdict to be returned unchanged, got %+v", verdict)
	}
	if verdict.Source != policy.SourceAutomated {
		t.Fatalf("Source = %q, want %q — no override row exists to Clear", verdict.Source, policy.SourceAutomated)
	}
}

func TestCompositeBlocklistChecker_NoOverrideNoAutoAllows(t *testing.T) {
	store := &fakeGovernanceStore{found: false}
	checker := &compositeBlocklistChecker{manualStore: store, auto: nil}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if verdict.Decision != policy.Allow {
		t.Fatalf("expected Allow with no override and no auto checker, got %v", verdict.Decision)
	}
	if verdict.Source != policy.SourceAllow {
		t.Fatalf("Source = %q, want %q — nothing evaluated this at all", verdict.Source, policy.SourceAllow)
	}
}

// TestCompositeBlocklistChecker_AutoErrorPropagates confirms an auto
// checker's own error is returned as-is, with no partial/zero Verdict
// carrying a misleading Source.
func TestCompositeBlocklistChecker_AutoErrorPropagates(t *testing.T) {
	wantErr := errors.New("advisory lookup exploded")
	store := &fakeGovernanceStore{found: false}
	auto := &spyAutoChecker{err: wantErr}
	checker := &compositeBlocklistChecker{manualStore: store, auto: auto}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected auto checker's error to propagate, got %v", err)
	}
	if verdict.Source != "" {
		t.Fatalf("expected a zero-value Verdict on error, got Source %q", verdict.Source)
	}
}

func TestCompositeBlocklistChecker_GetOverrideErrorPropagates(t *testing.T) {
	wantErr := errors.New("db exploded")
	store := &fakeGovernanceStore{err: wantErr}
	auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	checker := &compositeBlocklistChecker{manualStore: store, auto: auto}

	_, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected GetOverride's error to propagate, got %v", err)
	}
	if auto.called {
		t.Fatalf("expected auto checker to never be consulted when GetOverride itself errors")
	}
}
