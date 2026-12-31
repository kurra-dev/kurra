package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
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
func (f *fakeGovernanceStore) ListOverridesPage(ctx context.Context, tenantID string, flt artifactgovernance.ListFilter) (artifactgovernance.Page, error) {
	panic("not used by compositeBlocklistChecker")
}
func (f *fakeGovernanceStore) ApplyBatch(ctx context.Context, tenantID string, ops []artifactgovernance.BatchOp) ([]artifactgovernance.Override, error) {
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
	for _, decision := range []policy.Decision{policy.Allow, policy.Block} {
		t.Run(decision.String(), func(t *testing.T) {
			store := &fakeGovernanceStore{
				found:    true,
				override: artifactgovernance.Override{Decision: decision, Reason: "manual decision"},
			}
			auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block}} // deliberately opposite, to prove it's never consulted
			checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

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

// A scoped exception waives only the gate it names: an advisory exception
// lets an advisory refusal through but not a license one, and a new
// advisory outside the accepted list refuses again.
func TestCompositeBlocklistChecker_ScopedException(t *testing.T) {
	advisory := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1"}}}
	license := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	exception := artifactgovernance.Override{Decision: policy.Allow, Reason: "false positive", Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}}
	store := &fakeGovernanceStore{found: true, override: exception}
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisory, license}}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil || verdict.Decision != policy.Allow || verdict.Source != policy.SourceManual {
		t.Fatalf("accepted advisory: %+v, %v; want a manual allow", verdict, err)
	}

	license.verdict = policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateLicense}, Reasons: []string{"license denied"}}
	if verdict, _ := checker.Check(context.Background(), testPrincipal(), testArtifact()); verdict.Decision != policy.Block || verdict.Gates[0] != policy.GateLicense {
		t.Fatalf("license refusal under an advisory exception: %+v, want the license block", verdict)
	}

	license.verdict = policy.Verdict{Decision: policy.Allow}
	advisory.verdict.References = []string{"GHSA-1", "GHSA-2"}
	if verdict, _ := checker.Check(context.Background(), testPrincipal(), testArtifact()); verdict.Decision != policy.Block {
		t.Fatalf("new advisory under the exception: %+v, want block", verdict)
	}
}

// freshSpyChecker can re-evaluate; Check must not be used when it can.
type freshSpyChecker struct {
	spyAutoChecker
	rechecked bool
}

func (f *freshSpyChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	panic("Recheck must re-evaluate rather than read a stored verdict")
}

func (f *freshSpyChecker) Recheck(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	f.rechecked = true
	return f.verdict, f.err
}

func TestCompositeBlocklistChecker_Recheck(t *testing.T) {
	advisoryBlock := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1"}}
	allowAll := artifactgovernance.Override{Decision: policy.Allow, Reason: "r", Scope: artifactgovernance.ScopeAll}
	cases := []struct {
		name     string
		gate     string
		verdict  policy.Verdict
		err      error
		override *artifactgovernance.Override
		want     string
	}{
		{"advisory withdrawn", policy.GateAdvisory, policy.Verdict{Decision: policy.Allow}, nil, nil, blockindex.StatusResolved},
		{"advisory still refuses", policy.GateAdvisory, advisoryBlock, nil, nil, blockindex.StatusActive},
		{"covered by an exception", policy.GateAdvisory, advisoryBlock, nil, &allowAll, blockindex.StatusExcepted},
		{"exception for other advisories", policy.GateAdvisory, advisoryBlock, nil,
			&artifactgovernance.Override{Decision: policy.Allow, Reason: "r", Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-9"}}, blockindex.StatusActive},
		{"advisories still unreadable", policy.GateAdvisoryUnavailable, policy.Verdict{}, errors.New("down"), nil, ""},
		{"advisories readable again", policy.GateAdvisoryUnavailable, advisoryBlock, nil, nil, blockindex.StatusResolved},
		{"manual block lifted", policy.GateGovernance, policy.Verdict{}, nil, nil, blockindex.StatusResolved},
		{"manual block kept", policy.GateGovernance, policy.Verdict{}, nil, &artifactgovernance.Override{Decision: policy.Block}, blockindex.StatusActive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeGovernanceStore{}
			if tc.override != nil {
				store.found, store.override = true, *tc.override
			}
			auto := &freshSpyChecker{spyAutoChecker: spyAutoChecker{verdict: tc.verdict, err: tc.err}}
			checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}
			got, err := checker.Recheck(context.Background(), "o1", blockindex.Entry{TenantID: "t1", Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Gate: tc.gate})
			if err != nil || got != tc.want {
				t.Fatalf("Recheck = %q, %v; want %q", got, err, tc.want)
			}
			if tc.gate != policy.GateGovernance && !auto.rechecked {
				t.Error("automated gate was not re-evaluated")
			}
		})
	}
}

func TestCompositeBlocklistChecker_NoOverrideFallsThroughToAuto(t *testing.T) {
	store := &fakeGovernanceStore{found: false}
	auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"automated"}}}
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !auto.called {
		t.Fatalf("expected auto checker to be consulted when no manual override is found")
	}
	if verdict.Decision != policy.Block || len(verdict.Reasons) != 1 || verdict.Reasons[0] != "automated" {
		t.Fatalf("expected auto checker's verdict to be returned unchanged, got %+v", verdict)
	}
	if verdict.Source != policy.SourceAutomated {
		t.Fatalf("Source = %q, want %q — no override row exists to Clear", verdict.Source, policy.SourceAutomated)
	}
}

func TestCompositeBlocklistChecker_NoOverrideNoAutoAllows(t *testing.T) {
	store := &fakeGovernanceStore{found: false}
	checker := &compositeBlocklistChecker{manualStore: store, autos: nil}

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
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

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
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

	_, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected GetOverride's error to propagate, got %v", err)
	}
	if !auto.called {
		t.Fatalf("expected the auto checker to be asked: a block it returns must stand when the store fails")
	}
}

// An automated block outranks an unreadable manual store.
func TestCompositeBlocklistChecker_GetOverrideErrorBlockWins(t *testing.T) {
	store := &fakeGovernanceStore{err: errors.New("db exploded")}
	auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory"}}}
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{auto}}

	verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil || verdict.Decision != policy.Block {
		t.Fatalf("verdict = %+v, err = %v; want the automated block", verdict, err)
	}
}

// TestCompositeBlocklistChecker_ThreeWayComposition covers the new
// N-automated-checkers aggregation (checkAutos) added alongside license
// compliance riding in as a second automated layer next to
// advisory blocking: a manual override still wins over both automated
// checkers; two automated checkers disagreeing resolves to the more
// severe decision, with reasons taken only from the checker(s) that
// produced that tier; both automated checkers allowing stays Allow.
func TestCompositeBlocklistChecker_ThreeWayComposition(t *testing.T) {
	t.Run("manual override wins over both automated checkers", func(t *testing.T) {
		store := &fakeGovernanceStore{found: true, override: artifactgovernance.Override{Decision: policy.Allow, Reason: "reviewed"}}
		advisoryChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory"}}}
		licenseChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"license"}}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisoryChecker, licenseChecker}}

		verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Decision != policy.Allow || verdict.Source != policy.SourceManual {
			t.Fatalf("expected the manual override to win, got %+v", verdict)
		}
		if advisoryChecker.called || licenseChecker.called {
			t.Fatalf("expected neither automated checker to be consulted when a manual override is found")
		}
	})

	t.Run("automated checkers disagree, block wins with only the block checker's reasons", func(t *testing.T) {
		store := &fakeGovernanceStore{found: false}
		advisoryChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		licenseChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"license does not satisfy allow-list"}}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisoryChecker, licenseChecker}}

		verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Decision != policy.Block {
			t.Fatalf("expected Block to win over Allow, got %v", verdict.Decision)
		}
		if len(verdict.Reasons) != 1 || verdict.Reasons[0] != "license does not satisfy allow-list" {
			t.Fatalf("expected only the Block checker's reasons, got %+v", verdict.Reasons)
		}
		if verdict.Source != policy.SourceAutomated {
			t.Fatalf("Source = %q, want %q", verdict.Source, policy.SourceAutomated)
		}
	})

	t.Run("automated checkers disagree the other way around, block still wins regardless of order", func(t *testing.T) {
		store := &fakeGovernanceStore{found: false}
		advisoryChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"known malicious"}}}
		licenseChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisoryChecker, licenseChecker}}

		verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Decision != policy.Block {
			t.Fatalf("expected Block to win over Allow, got %v", verdict.Decision)
		}
		if len(verdict.Reasons) != 1 || verdict.Reasons[0] != "known malicious" {
			t.Fatalf("expected only the Block checker's reasons, got %+v", verdict.Reasons)
		}
	})

	t.Run("both automated checkers allow, stays allow", func(t *testing.T) {
		store := &fakeGovernanceStore{found: false}
		advisoryChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		licenseChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisoryChecker, licenseChecker}}

		verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Decision != policy.Allow {
			t.Fatalf("expected Allow, got %v", verdict.Decision)
		}
		if len(verdict.Reasons) != 0 {
			t.Fatalf("expected no reasons on a clean Allow, got %+v", verdict.Reasons)
		}
		if !advisoryChecker.called || !licenseChecker.called {
			t.Fatalf("expected both automated checkers to be consulted")
		}
	})

	t.Run("nil entries in autos are skipped, matching an unwired/OSS twin", func(t *testing.T) {
		store := &fakeGovernanceStore{found: false}
		licenseChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"moderate"}}}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{nil, licenseChecker}}

		verdict, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Decision != policy.Block {
			t.Fatalf("expected the non-nil checker's verdict to be used, got %v", verdict.Decision)
		}
	})

	t.Run("an automated checker's error propagates when nothing blocks", func(t *testing.T) {
		wantErr := errors.New("license fetch exploded")
		store := &fakeGovernanceStore{found: false}
		advisoryChecker := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		licenseChecker := &spyAutoChecker{err: wantErr}
		checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{advisoryChecker, licenseChecker}}

		_, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected the failing checker's error to propagate, got %v", err)
		}
	})
}
