package governance

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// staticSettings resolves every tenant to the same settings, or fails.
type staticSettings struct {
	values map[string]any
	err    error
}

func (s staticSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return s.values, s.err
}

var blockAction = staticSettings{values: map[string]any{tenancy.ReputationActionKey: tenancy.ReputationActionBlock}}

func TestExceptedReputation(t *testing.T) {
	inner := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"looks like lodash"}}}
	store := &fakeGovernanceStore{}
	rep := &exceptedReputation{inner: inner, store: store, settings: blockAction}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "lodahs"}

	if v, _ := rep.Check(context.Background(), principal, art); v.Decision != policy.Block {
		t.Fatalf("no exception: %+v, want block", v)
	}
	entry := blockindex.Entry{TenantID: "t1", Ecosystem: "npm", Name: "lodahs", Gate: policy.GateReputation}
	if s, _ := rep.Recheck(context.Background(), "o1", entry); s != blockindex.StatusActive {
		t.Fatalf("recheck without exception = %q", s)
	}

	store.found, store.override = true, artifactgovernance.Override{Decision: policy.Allow, Scope: policy.GateMinAge, Reason: "r"}
	if v, _ := rep.Check(context.Background(), principal, art); v.Decision != policy.Block {
		t.Fatalf("a min_age exception must not lift a reputation block: %+v", v)
	}

	store.override.Scope = policy.GateReputation
	if v, _ := rep.Check(context.Background(), principal, art); v.Decision != policy.Allow || v.Source != policy.SourceManual {
		t.Fatalf("reputation exception: %+v, want a manual allow", v)
	}
	if s, _ := rep.Recheck(context.Background(), "o1", entry); s != blockindex.StatusExcepted {
		t.Fatalf("recheck with exception = %q", s)
	}

	inner.verdict = policy.Verdict{Decision: policy.Allow}
	if s, _ := rep.Recheck(context.Background(), "o1", entry); s != blockindex.StatusResolved {
		t.Fatalf("recheck once no longer blocked = %q", s)
	}
}

// Under the default warn action a name the detector blocks is served with a
// warning; an engine error and unreadable settings still refuse.
func TestExceptedReputation_Action(t *testing.T) {
	inner := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"looks like lodash"}}}
	rep := &exceptedReputation{inner: inner, store: &fakeGovernanceStore{}, settings: staticSettings{values: map[string]any{}}}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "lodahs"}

	if v, err := rep.Check(context.Background(), principal, art); err != nil || v.Decision != policy.Warn || len(v.Reasons) == 0 {
		t.Fatalf("default action: %+v, %v; want a warning with the reasons", v, err)
	}
	entry := blockindex.Entry{TenantID: "t1", Ecosystem: "npm", Name: "lodahs", Gate: policy.GateReputation}
	if s, _ := rep.Recheck(context.Background(), "o1", entry); s != blockindex.StatusResolved {
		t.Fatalf("recheck under warn = %q, want resolved", s)
	}

	rep.settings = staticSettings{err: errors.New("settings down")}
	if v, _ := rep.Check(context.Background(), principal, art); v.Decision != policy.Block {
		t.Fatalf("unreadable settings: %+v, want the block to stand", v)
	}

	rep.settings = staticSettings{values: map[string]any{}}
	inner.err = errors.New("engine down")
	if _, err := rep.Check(context.Background(), principal, art); err == nil {
		t.Fatal("an engine error must surface so the gateway fails secure")
	}
}

func TestGovernanceExemptions(t *testing.T) {
	store := &fakeGovernanceStore{found: true, override: artifactgovernance.Override{Decision: policy.Allow, Scope: policy.GateMinAge, Reason: "vetted"}}
	ex, err := governanceExemptions{store: store}.Exempt(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "p", Version: "1.0.0"})
	if err != nil || !ex.Exempt || ex.Reason != "exception: vetted" {
		t.Fatalf("Exempt = %+v, %v", ex, err)
	}
	store.override.Scope = policy.GateLicense
	if ex, _ := (governanceExemptions{store: store}).Exempt(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "p"}); ex.Exempt {
		t.Fatal("a license exception must not waive the release age")
	}
}
