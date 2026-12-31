package governance

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fixedFloors struct{ f tenancy.Floors }

func (r fixedFloors) Floors(context.Context, string) (tenancy.Floors, error) { return r.f, nil }

// guarded is what an evaluation reads: the stored exception, marked with the
// gates the organization's settings bar it from waiving.
func guarded(org map[string]any, row artifactgovernance.Override) artifactgovernance.GuardedStore {
	return artifactgovernance.GuardedStore{
		Store:  &fakeGovernanceStore{found: true, override: row},
		Floors: fixedFloors{tenancy.FloorsOf(org)},
	}
}

var unscopedAllow = artifactgovernance.Override{Decision: policy.Allow, Reason: "vetted"}

func advisoryBlock() policy.Verdict {
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"GHSA-1"}, Gates: []string{policy.GateAdvisory}, References: []string{"GHSA-1"}}
}

func licenseBlock() policy.Verdict {
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"GPL"}, Gates: []string{policy.GateLicense}}
}

func TestComposite_UnscopedAllowDoesNotWaiveARequiredAdvisoryGate(t *testing.T) {
	advisory := &spyAutoChecker{verdict: advisoryBlock()}
	license := &spyAutoChecker{verdict: licenseBlock()}
	org := map[string]any{"advisory_block_severity": "high"}
	checker := &compositeBlocklistChecker{manualStore: guarded(org, unscopedAllow), autos: []cache.BlocklistChecker{advisory, license}}

	v, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil {
		t.Fatal(err)
	}
	if !advisory.called || !license.called {
		t.Fatal("the automated checks did not run: the unscoped allow short-circuited")
	}
	if v.Decision != policy.Block || len(v.Gates) != 1 || v.Gates[0] != policy.GateAdvisory {
		t.Fatalf("verdict %+v, want the advisory block alone (the licence one is waived)", v)
	}
}

func TestComposite_AdvisoryRequiredByEnablingItAloneBarsTheSourceDownRefusal(t *testing.T) {
	down := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisoryUnavailable}}}
	org := map[string]any{"advisory_block_enabled": true}
	checker := &compositeBlocklistChecker{manualStore: guarded(org, unscopedAllow), autos: []cache.BlocklistChecker{down}}

	if v, _ := checker.Check(context.Background(), testPrincipal(), testArtifact()); v.Decision != policy.Block {
		t.Fatalf("verdict %+v, want the fail-closed refusal to stand", v)
	}
}

// A required gate the composite does not evaluate leaves the unscoped allow as
// it was: an outright allow, with no automated check run.
func TestComposite_OtherRequiredGatesKeepTheShortCircuit(t *testing.T) {
	advisory := &spyAutoChecker{verdict: advisoryBlock()}
	org := map[string]any{"min_age_days": 7.0, "signature_policy": "require"}
	checker := &compositeBlocklistChecker{manualStore: guarded(org, unscopedAllow), autos: []cache.BlocklistChecker{advisory}}

	v, err := checker.Check(context.Background(), testPrincipal(), testArtifact())
	if err != nil || v.Decision != policy.Allow || v.Source != policy.SourceManual {
		t.Fatalf("verdict %+v, err %v; want the manual allow", v, err)
	}
	if advisory.called {
		t.Fatal("the automated checks ran for an org with no advisory floor")
	}
}

func TestComposite_AllowModeHonoursTheException(t *testing.T) {
	advisory := &spyAutoChecker{verdict: advisoryBlock()}
	org := map[string]any{"advisory_block_severity": "high", "floor_exceptions": "allow"}
	checker := &compositeBlocklistChecker{manualStore: guarded(org, unscopedAllow), autos: []cache.BlocklistChecker{advisory}}

	if v, _ := checker.Check(context.Background(), testPrincipal(), testArtifact()); v.Decision != policy.Allow {
		t.Fatalf("verdict %+v, want the exception honoured under allow", v)
	}
}

func TestComposite_RecheckReportsABarredRefusalActive(t *testing.T) {
	org := map[string]any{"advisory_block_severity": "high"}
	advisory := &spyAutoChecker{verdict: advisoryBlock()}
	checker := &compositeBlocklistChecker{manualStore: guarded(org, unscopedAllow), autos: []cache.BlocklistChecker{advisory}}
	entry := blockindex.Entry{TenantID: "t1", Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Gate: policy.GateAdvisory}

	if s, err := checker.Recheck(context.Background(), "o1", entry); err != nil || s != blockindex.StatusActive {
		t.Fatalf("barred advisory refusal: %q, %v; want active", s, err)
	}

	// The licence refusal is not barred, so the same exception still covers it.
	checker.autos = []cache.BlocklistChecker{&spyAutoChecker{verdict: licenseBlock()}}
	entry.Gate = policy.GateLicense
	if s, err := checker.Recheck(context.Background(), "o1", entry); err != nil || s != blockindex.StatusExcepted {
		t.Fatalf("licence refusal: %q, %v; want excepted", s, err)
	}
}

func TestExemptions_RequiredGateIsNotExempted(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "p", Version: "1.0.0"}
	principal := auth.Principal{TenantID: "t1"}
	ctx := context.Background()

	for name, tc := range map[string]struct {
		org    map[string]any
		exempt func(store artifactgovernance.Store) bool
	}{
		"min_age": {map[string]any{"min_age_days": 7.0}, func(s artifactgovernance.Store) bool {
			ex, _ := governanceExemptions{store: s}.Exempt(ctx, principal, art)
			return ex.Exempt
		}},
	} {
		if tc.exempt(guarded(tc.org, unscopedAllow)) {
			t.Errorf("%s: an exception waived a gate the organization requires", name)
		}
		scoped := unscopedAllow
		scoped.Scope = policy.GateLicense
		if tc.exempt(guarded(tc.org, scoped)) {
			t.Errorf("%s: a licence exception waived the gate", name)
		}
		// A different gate being required leaves this one exemptable.
		if !tc.exempt(guarded(map[string]any{"advisory_block_severity": "high"}, unscopedAllow)) {
			t.Errorf("%s: an exception was refused though only advisory blocking is required", name)
		}
		if !tc.exempt(guarded(mergeOrg(tc.org, map[string]any{"floor_exceptions": "allow"}), unscopedAllow)) {
			t.Errorf("%s: allow mode did not honour the exception", name)
		}
	}
}

func mergeOrg(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// An unreadable floor never serves an exception.
func TestExemptions_FloorsErrorRefusesTheExemption(t *testing.T) {
	store := artifactgovernance.GuardedStore{Store: &fakeGovernanceStore{found: true, override: unscopedAllow}, Floors: nil}
	ex, err := governanceExemptions{store: store}.Exempt(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "p"})
	if err == nil || ex.Exempt {
		t.Fatalf("Exempt = %+v, %v; want an error and no exemption", ex, err)
	}
}

func TestScopedException(t *testing.T) {
	for name, tc := range map[string]struct {
		o    artifactgovernance.Override
		want bool
	}{
		"unscoped":                       {artifactgovernance.Override{Decision: policy.Allow}, false},
		"scoped":                         {artifactgovernance.Override{Decision: policy.Allow, Scope: policy.GateLicense}, true},
		"block":                          {artifactgovernance.Override{Decision: policy.Block, Barred: []string{policy.GateAdvisory}}, false},
		"barred gate the composite runs": {artifactgovernance.Override{Decision: policy.Allow, Barred: []string{policy.GateAdvisoryUnavailable}}, true},
		"barred gate it does not run":    {artifactgovernance.Override{Decision: policy.Allow, Barred: []string{policy.GateMinAge, policy.GateSignature}}, false},
	} {
		if got := scopedException(tc.o); got != tc.want {
			t.Errorf("%s: scopedException = %v, want %v", name, got, tc.want)
		}
	}
}

// Every evaluation of an exception reads through the guarded store: the pg
// store that holds exceptions is constructed in one place only.
func TestExceptionStoresAreOnlyBuiltGuarded(t *testing.T) {
	onlyBuiltIn(t, "internal/artifactgovernance/postgres", "NewStore")
}

func onlyBuiltIn(t *testing.T, pgPath, helper string) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		alias := ""
		for _, imp := range file.Imports {
			if strings.HasSuffix(strings.Trim(imp.Path.Value, `"`), pgPath) {
				alias = "postgres"
				if imp.Name != nil {
					alias = imp.Name.Name
				}
			}
		}
		if alias == "" {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == alias && sel.Sel.Name == "New" {
						found++
						if fn.Name.Name != helper {
							t.Errorf("%s: %s builds the %s store without the floors guard", e.Name(), fn.Name.Name, pgPath)
						}
					}
				}
				return true
			})
		}
	}
	if found != 1 {
		t.Errorf("found %d constructions of the %s store, want exactly the guarded helper's", found, pgPath)
	}
}

// A missing floors resolver or store is a wiring error at every evaluation
// site, never a check that serves exceptions unguarded.
func TestEvaluationSitesRequireTheGuardedStore(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s accepted a missing floors resolver or store", name)
			}
		}()
		f()
	}
	mustPanic("NewStore", func() { NewStore(nil, nil) })
	mustPanic("NewMinAge", func() { NewMinAge(nil, nil, nil, nil, nil) })
	mustPanic("NewReputation", func() { NewReputation(nil, staticSettings{}) })

	store := NewStore(nil, fixedFloors{})
	if store.Floors == nil || store.Store == nil {
		t.Fatalf("NewStore = %+v", store)
	}
}
