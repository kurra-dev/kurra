package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type staticAuto struct {
	v   policy.Verdict
	err error
}

func (s staticAuto) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return s.v, s.err
}

// An automated checker that has already said Block must not be undone by a
// later one that errors: the gateway lets a failed lookup through unless the
// tenant opted into fail-closed.
func TestCompositeKeepsABlockWhenALaterCheckerErrors(t *testing.T) {
	blockAuto := staticAuto{v: policy.Verdict{Decision: policy.Block, Reasons: []string{"known malicious"}, Gates: []string{policy.GateAdvisory}}}
	failAuto := staticAuto{err: errors.New("license store down")}
	checker := &compositeBlocklistChecker{manualStore: newGovernanceFakeStore(), autos: []cache.BlocklistChecker{blockAuto, failAuto}}

	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "event-stream", Path: "event-stream-3.3.6.tgz"}

	v, err := checker.Check(context.Background(), principal, art)
	if v.Decision != policy.Block || err != nil {
		t.Errorf("composite dropped an earlier Block when a later checker errored: decision = %v, err = %v", v.Decision, err)
	}

	// End to end through the gateway (default posture, not fail-closed).
	adapter := &gatewayFakeAdapter{}
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Blocklist = checker
	_, _, ferr := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var blocked *cache.ErrArtifactBlocked
	if !errors.As(ferr, &blocked) {
		t.Errorf("gateway fetch of an artifact an automated checker blocked: err = %v, upstream calls = %d, want ErrArtifactBlocked and 0 calls", ferr, adapter.calls)
	}
}

// The strongest outcome among the automated checkers wins in any order:
// block, then a failure, then allow.
func TestCompositeBlocklistChecker_FailureOrdering(t *testing.T) {
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"known malicious"}, Gates: []string{policy.GateAdvisory}}
	warn := policy.Verdict{Decision: policy.Warn, Reasons: []string{"odd"}}
	allow := policy.Verdict{Decision: policy.Allow}
	errA, errB := errors.New("a down"), errors.New("b down")

	tests := []struct {
		name      string
		autos     []*spyAutoChecker
		want      policy.Decision
		wantErrIs []error
	}{
		{"error then block", []*spyAutoChecker{{err: errA}, {verdict: block}}, policy.Block, nil},
		{"block then two errors", []*spyAutoChecker{{verdict: block}, {err: errA}, {err: errB}}, policy.Block, nil},
		{"warn then error", []*spyAutoChecker{{verdict: warn}, {err: errA}}, policy.Allow, []error{errA}},
		{"allow then error", []*spyAutoChecker{{verdict: allow}, {err: errA}}, policy.Allow, []error{errA}},
		{"two errors join", []*spyAutoChecker{{err: errA}, {err: errB}}, policy.Allow, []error{errA, errB}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var autos []cache.BlocklistChecker
			for _, a := range tt.autos {
				autos = append(autos, a)
			}
			checker := &compositeBlocklistChecker{manualStore: &fakeGovernanceStore{}, autos: autos}

			v, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
			for _, a := range tt.autos {
				if !a.called {
					t.Errorf("a checker was not asked after another failed or blocked")
				}
			}
			if len(tt.wantErrIs) == 0 {
				if err != nil || v.Decision != tt.want || v.Source != policy.SourceAutomated {
					t.Fatalf("verdict = %+v, err = %v; want a nil-error %v", v, err, tt.want)
				}
				return
			}
			if err == nil || v.Decision != policy.Allow || v.Source != "" {
				t.Fatalf("verdict = %+v, err = %v; want a zero verdict and an error", v, err)
			}
			for _, want := range tt.wantErrIs {
				if !errors.Is(err, want) {
					t.Errorf("err = %v does not wrap %v", err, want)
				}
			}
		})
	}
}

// A single failure is returned as it came, not wrapped.
func TestCompositeBlocklistChecker_SingleFailureIsUnwrapped(t *testing.T) {
	wantErr := errors.New("down")
	checker := &compositeBlocklistChecker{
		manualStore: &fakeGovernanceStore{},
		autos:       []cache.BlocklistChecker{&spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}, &spyAutoChecker{err: wantErr}},
	}
	if _, err := checker.Check(context.Background(), testPrincipal(), testArtifact()); err != wantErr {
		t.Fatalf("err = %v, want the checker's own error", err)
	}
}

// An exception waives a refusal, never a failure: with the only block waived
// and another checker down, the answer is the failure, not an allow.
func TestCompositeBlocklistChecker_ExceptionDoesNotWaiveAFailure(t *testing.T) {
	wantErr := errors.New("license store down")
	advisory := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1"}}}
	license := &spyAutoChecker{err: wantErr}
	exception := artifactgovernance.Override{Decision: policy.Allow, Reason: "false positive", Scope: policy.GateAdvisory, AcceptedAdvisoryIDs: []string{"GHSA-1"}}
	checker := &compositeBlocklistChecker{manualStore: &fakeGovernanceStore{found: true, override: exception}, autos: []cache.BlocklistChecker{advisory, license}}

	v, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if !errors.Is(err, wantErr) || v.Source != "" {
		t.Fatalf("verdict = %+v, err = %v; want the failure and a zero verdict", v, err)
	}
}

// When the manual store cannot be read, an automated block still stands; with
// no block the store's error is what the gateway sees.
func TestCompositeBlocklistChecker_GetOverrideErrorWithAutoBlock(t *testing.T) {
	storeErr := errors.New("db exploded")
	store := &fakeGovernanceStore{err: storeErr}
	block := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"known malicious"}, Gates: []string{policy.GateAdvisory}}}
	checker := &compositeBlocklistChecker{manualStore: store, autos: []cache.BlocklistChecker{block}}

	v, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil || v.Decision != policy.Block {
		t.Fatalf("verdict = %+v, err = %v; want the automated block with a nil error", v, err)
	}

	// An auto that fails as well gives the store's error, not a verdict.
	checker.autos = []cache.BlocklistChecker{&spyAutoChecker{err: errors.New("down")}}
	if _, err := checker.Check(context.Background(), testPrincipal(), testArtifact()); !errors.Is(err, storeErr) {
		t.Fatalf("err = %v, want the store's error", err)
	}
}
