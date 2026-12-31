package governance

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// packageStore holds a package's overrides and answers both a per-version
// GetOverride and a whole-package read from them, counting each.
type packageStore struct {
	fakeGovernanceStore
	rows       []artifactgovernance.Override
	gets, list int
}

func (s *packageStore) GetOverride(_ context.Context, _ string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	s.gets++
	o, found := artifactgovernance.ResolveOverride(s.stored(art.Ecosystem, art.Hosted), art.Ecosystem, art.Name, art.Version)
	return o, found, nil
}

func (s *packageStore) PackageOverrides(_ context.Context, _, ecosystem, _ string, hosted bool) ([]artifactgovernance.Override, error) {
	s.list++
	return s.stored(ecosystem, hosted), nil
}

func (s *packageStore) stored(ecosystem string, hosted bool) []artifactgovernance.Override {
	var out []artifactgovernance.Override
	for _, o := range s.rows {
		if o.Ecosystem == artifactgovernance.StoredEcosystem(ecosystem, hosted) {
			out = append(out, o)
		}
	}
	return out
}

// noListStore is packageStore without the whole-package read.
type noListStore struct {
	fakeGovernanceStore
	ps *packageStore
}

func (s *noListStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	return s.ps.GetOverride(ctx, tenantID, art)
}

// CheckVersions judges every version as Check does, reading the package's
// overrides once when the store can and one version at a time when it cannot.
func TestCompositeBlocklistChecker_CheckVersionsMatchesCheck(t *testing.T) {
	rows := []artifactgovernance.Override{
		{Ecosystem: "npm-published", Name: "left-pad", Decision: policy.Block, Reason: "whole package"},
		{Ecosystem: "npm-published", Name: "left-pad", Version: "1.0.0", Decision: policy.Allow, Reason: "reviewed"},
		{Ecosystem: "npm-published", Name: "left-pad", Version: "1.1.0", Decision: policy.Allow, Reason: "advisory only", Scope: policy.GateAdvisory},
	}
	versions := []string{"1.0.0", "1.1.0", "2.0.0"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Hosted: true}
	floors := fixedFloors{tenancy.FloorsOf(nil)}

	for _, batched := range []bool{true, false} {
		ps := &packageStore{rows: rows}
		var store artifactgovernance.Store = ps
		if !batched {
			store = &noListStore{ps: ps}
		}
		auto := &spyAutoChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		checker := &compositeBlocklistChecker{manualStore: artifactgovernance.GuardedStore{Store: store, Floors: floors}, autos: []cache.BlocklistChecker{auto}}

		got, err := checker.CheckVersions(context.Background(), testPrincipal(), art, versions)
		if err != nil {
			t.Fatalf("batched=%v: %v", batched, err)
		}
		if batched && (ps.list != 1 || ps.gets != 0) {
			t.Fatalf("batched: %d package reads and %d per-version reads, want 1 and 0", ps.list, ps.gets)
		}
		if !batched && ps.gets != len(versions) {
			t.Fatalf("unbatched: %d per-version reads, want %d", ps.gets, len(versions))
		}
		for _, v := range versions {
			a := art
			a.Version = v
			want, err := checker.Check(context.Background(), testPrincipal(), a)
			if err != nil {
				t.Fatal(err)
			}
			verdict, listed := got[v]
			if want.Decision == policy.Allow {
				if listed {
					t.Errorf("batched=%v %s: allowed by Check but returned %+v", batched, v, verdict)
				}
				continue
			}
			if !listed || verdict.Decision != want.Decision || verdict.Source != want.Source || len(verdict.Reasons) != len(want.Reasons) {
				t.Errorf("batched=%v %s: CheckVersions %+v (listed %v), Check %+v", batched, v, verdict, listed, want)
			}
		}
		if _, allowed := got["1.0.0"]; got["2.0.0"].Decision != policy.Block || allowed {
			t.Errorf("batched=%v: verdicts %+v, want 2.0.0 blocked by the whole-package row and 1.0.0 allowed", batched, got)
		}
	}
}
