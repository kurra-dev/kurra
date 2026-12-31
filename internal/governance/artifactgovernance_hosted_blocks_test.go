package governance

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ecosystemStore holds one ecosystem's overrides, answering GetOverride from
// them as the store does and reading them whole.
type ecosystemStore struct {
	fakeGovernanceStore
	rows  []artifactgovernance.Override
	reads int
}

func (s *ecosystemStore) GetOverride(_ context.Context, _ string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	o, found := artifactgovernance.ResolveOverride(s.stored(art.Ecosystem, art.Hosted), art.Ecosystem, art.Name, art.Version)
	return o, found, nil
}

func (s *ecosystemStore) EcosystemOverrides(_ context.Context, _, ecosystem string, hosted bool) ([]artifactgovernance.Override, error) {
	s.reads++
	return s.stored(ecosystem, hosted), nil
}

// stored is the rows stored under the ecosystem a hosted or a mirrored
// package's overrides are written to.
func (s *ecosystemStore) stored(ecosystem string, hosted bool) []artifactgovernance.Override {
	var out []artifactgovernance.Override
	for _, o := range s.rows {
		if o.Ecosystem == artifactgovernance.StoredEcosystem(ecosystem, hosted) {
			out = append(out, o)
		}
	}
	return out
}

// publicOnlyAuto blocks every artifact that is not hosted, as the automated
// checkers' sources only speak about public packages.
type publicOnlyAuto struct{}

func (publicOnlyAuto) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Hosted {
		return policy.Verdict{Decision: policy.Allow}, nil
	}
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory"}, Gates: []string{policy.GateAdvisory}}, nil
}

// For a hosted artifact, HostedBlocks answers what Check does, from one read
// of the overrides of the ecosystem's hosted packages; an override of the
// mirrors' package of the same name plays no part.
func TestCompositeBlocklistChecker_HostedBlocksMatchesCheck(t *testing.T) {
	store := &ecosystemStore{rows: []artifactgovernance.Override{
		{Ecosystem: "rubygems-published", Name: "rails", Decision: policy.Block, Reason: "whole gem"},
		{Ecosystem: "rubygems-published", Name: "rails", Version: "7.0.0", Decision: policy.Allow, Reason: "reviewed"},
		{Ecosystem: "rubygems-published", Name: "rails", Version: "7.1.0", Decision: policy.Allow, Reason: "advisory only", Scope: policy.GateAdvisory},
		{Ecosystem: "rubygems-published", Name: "rack", Version: "3.0.0", Decision: policy.Block, Reason: "bad build"},
		{Ecosystem: "rubygems", Name: "sinatra", Decision: policy.Block, Reason: "the mirrors' sinatra"},
	}}
	checker := &compositeBlocklistChecker{
		manualStore: artifactgovernance.GuardedStore{Store: store, Floors: fixedFloors{tenancy.FloorsOf(nil)}},
		autos:       []cache.BlocklistChecker{publicOnlyAuto{}},
	}
	blocks, err := checker.HostedBlocks(context.Background(), testPrincipal(), "rubygems", true)
	if err != nil || blocks == nil {
		t.Fatalf("HostedBlocks = %v, %v", blocks, err)
	}
	if store.reads != 1 {
		t.Fatalf("overrides read %d times, want once", store.reads)
	}
	for _, c := range []struct{ name, version string }{
		{"rails", "7.0.0"}, {"rails", "7.1.0"}, {"rails", "7.2.0"},
		{"rack", "3.0.0"}, {"rack", "3.1.0"}, {"sinatra", "4.0.0"},
	} {
		want, err := checker.Check(context.Background(), testPrincipal(), registry.Artifact{Ecosystem: "rubygems", Name: c.name, Version: c.version, Hosted: true})
		if err != nil {
			t.Fatal(err)
		}
		verdict, blocked := blocks.Blocked(c.name, c.version)
		if blocked != (want.Decision == policy.Block) || blocked && verdict.Decision != policy.Block {
			t.Errorf("%s %s: HostedBlocks blocked=%v, Check %+v", c.name, c.version, blocked, want)
		}
	}
	if blocks.Fingerprint() == "" {
		t.Fatal("no fingerprint")
	}
	if _, blocked := blocks.Blocked("sinatra", "4.0.0"); blocked {
		t.Fatal("an override of the mirrors' sinatra blocked the hosted one")
	}
	mirrors, err := checker.HostedBlocks(context.Background(), testPrincipal(), "rubygems", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, blocked := mirrors.Blocked("sinatra", "4.0.0"); !blocked {
		t.Fatal("the mirrors' blocks miss the override of the mirrors' sinatra")
	}
	if _, blocked := mirrors.Blocked("rack", "3.0.0"); blocked {
		t.Fatal("an override of the hosted rack blocked the mirrors' one")
	}

	store.rows = store.rows[:3]
	again, err := checker.HostedBlocks(context.Background(), testPrincipal(), "rubygems", true)
	if err != nil {
		t.Fatal(err)
	}
	if again.Fingerprint() == blocks.Fingerprint() {
		t.Fatal("the fingerprint did not change with the overrides")
	}
}
