//go:build enterprise

package main

// Integration test for the seam between internal/cache.Gateway and the
// real enterprise governance stack. Every piece involved already has its
// own isolated unit tests: internal/cache's own BlocklistChecker gating
// (TestGatewayFetch_BlocklistBlocked_NeverCallsUpstream etc.) is proven
// against a synthetic fakeBlocklistChecker, never a real one; each real
// implementation (enterprise/artifactgovernance.Checker,
// enterprise/advisoryquarantine.Checker, and this package's own
// compositeBlocklistChecker in artifactgovernance_enterprise.go) is
// proven in isolation against fakes on its *other* side (a fake Store, a
// fake cache.BlocklistChecker). Nothing wires the real, non-fake pieces
// together the way cmd/kurra's own startup actually does and proves a
// real cache.Gateway.Fetch call comes back blocked — a mismatch at any
// one of those seams (a field cache.Gateway expects that the composite
// never sets, a version-resolution difference between the two real
// Checkers, etc.) would pass every existing test and only show up here,
// or in production. Store stays in-memory in both tests below, same as
// every other test in this file and its siblings — this is about proving
// the Go-level wiring, not Postgres.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/advisoryquarantine"
	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// alwaysLicensedEntitlement reports every feature licensed — neither
// integration test below is about entitlement gating itself (each real
// Checker's own package already covers that), just what happens once a
// tenant is licensed.
type alwaysLicensedEntitlement struct{}

func (alwaysLicensedEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (alwaysLicensedEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return true, nil
}

var _ entitlement.Checker = alwaysLicensedEntitlement{}

// governanceFakeStore is a full in-memory artifactgovernance.Store, same
// (ecosystem, name, version) keying — version "" as its own whole-name
// row — as artifactgovernance's own package-level fakeStore
// (artifactgovernance_test.go), which this file can't import since it
// lives in a _test.go file.
type governanceFakeStore struct {
	overrides map[[3]string]artifactgovernance.Override
}

func newGovernanceFakeStore() *governanceFakeStore {
	return &governanceFakeStore{overrides: make(map[[3]string]artifactgovernance.Override)}
}

func (f *governanceFakeStore) SetOverride(ctx context.Context, tenantID string, o artifactgovernance.Override) (artifactgovernance.Override, error) {
	f.overrides[[3]string{o.Ecosystem, o.Name, o.Version}] = o
	return o, nil
}

func (f *governanceFakeStore) ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error {
	delete(f.overrides, [3]string{ecosystem, name, version})
	return nil
}

func (f *governanceFakeStore) ListOverrides(ctx context.Context, tenantID string) ([]artifactgovernance.Override, error) {
	out := make([]artifactgovernance.Override, 0, len(f.overrides))
	for _, o := range f.overrides {
		out = append(out, o)
	}
	return out, nil
}

func (f *governanceFakeStore) ListOverridesPage(ctx context.Context, tenantID string, flt artifactgovernance.ListFilter) (artifactgovernance.Page, error) {
	panic("not used by the gateway tests")
}

func (f *governanceFakeStore) ApplyBatch(ctx context.Context, tenantID string, ops []artifactgovernance.BatchOp) ([]artifactgovernance.Override, error) {
	panic("not used by the gateway tests")
}

func (f *governanceFakeStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, art.Version}]; ok {
		return o, true, nil
	}
	if o, ok := f.overrides[[3]string{art.Ecosystem, art.Name, ""}]; ok {
		return o, true, nil
	}
	return artifactgovernance.Override{}, false, nil
}

var _ artifactgovernance.Store = (*governanceFakeStore)(nil)

// quarantineFakeStore is a full in-memory advisoryquarantine.Store —
// same shape as that package's own fakeStore (advisoryquarantine_test.go,
// equally unimportable from here).
type quarantineFakeStore struct {
	verdicts map[[3]string]advisoryquarantine.Verdict
}

func newQuarantineFakeStore() *quarantineFakeStore {
	return &quarantineFakeStore{verdicts: make(map[[3]string]advisoryquarantine.Verdict)}
}

func (f *quarantineFakeStore) SetVerdict(ctx context.Context, tenantID string, v advisoryquarantine.Verdict) (advisoryquarantine.Verdict, error) {
	f.verdicts[[3]string{v.Ecosystem, v.Name, v.Version}] = v
	return v, nil
}

func (f *quarantineFakeStore) GetVerdict(ctx context.Context, tenantID string, art registry.Artifact) (advisoryquarantine.Verdict, bool, error) {
	v, ok := f.verdicts[[3]string{art.Ecosystem, art.Name, art.Version}]
	return v, ok, nil
}

func (f *quarantineFakeStore) ListVerdicts(ctx context.Context, tenantID string) ([]advisoryquarantine.Verdict, error) {
	out := make([]advisoryquarantine.Verdict, 0, len(f.verdicts))
	for _, v := range f.verdicts {
		out = append(out, v)
	}
	return out, nil
}

var _ advisoryquarantine.Store = (*quarantineFakeStore)(nil)

// gatewayFakeAdapter is a minimal registry.Adapter double — same shape as
// internal/cache/cache_test.go's own fakeAdapter, reimplemented here
// since that one is unexported in a different package.
type gatewayFakeAdapter struct {
	calls int
}

func (f *gatewayFakeAdapter) Name() string { return "npm" }

func (f *gatewayFakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(bytes.NewBufferString("tarball-bytes")), nil
}

var _ registry.Adapter = (*gatewayFakeAdapter)(nil)

// TestGatewayFetch_RealManualOverride_BlocksFetch wires a real
// compositeBlocklistChecker — the same type newArtifactGovernanceChecker
// builds at startup — with a real, populated artifactgovernance.Store
// into a real cache.Gateway, and proves a manually denylisted (ecosystem,
// name, version) actually stops Gateway.Fetch, never reaching upstream —
// and that a *different* version of the same package, with no override
// row, is unaffected, so this isn't just "everything gets blocked."
func TestGatewayFetch_RealManualOverride_BlocksFetch(t *testing.T) {
	store := newGovernanceFakeStore()
	_, err := store.SetOverride(context.Background(), "t1", artifactgovernance.Override{
		Ecosystem: "npm", Name: "left-pad", Version: "1.0.0",
		Decision: policy.Block, Reason: "known malicious release",
	})
	if err != nil {
		t.Fatalf("SetOverride: %v", err)
	}

	checker := &compositeBlocklistChecker{manualStore: store, autos: nil}

	adapter := &gatewayFakeAdapter{}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Blocklist = checker

	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}

	blockedArt := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	_, _, err = gw.Fetch(context.Background(), principal, blockedArt)
	var blocked *cache.ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected ErrArtifactBlocked for the overridden version, got %v", err)
	}
	if blocked.Verdict.Decision != policy.Block {
		t.Fatalf("Decision = %v, want %v", blocked.Verdict.Decision, policy.Block)
	}
	if blocked.Verdict.Source != policy.SourceManual {
		t.Fatalf("Source = %q, want %q", blocked.Verdict.Source, policy.SourceManual)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected upstream never called for a blocked artifact, got %d calls", adapter.calls)
	}

	allowedArt := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-2.0.0.tgz"}
	if _, _, err := gw.Fetch(context.Background(), principal, allowedArt); err != nil {
		t.Fatalf("expected the non-overridden version to fetch cleanly, got %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 upstream call for the non-overridden version, got %d", adapter.calls)
	}
}

// TestGatewayFetch_RealAutomatedQuarantine_BlocksFetch wires the same
// compositeBlocklistChecker with no manual override configured, so it
// falls through to a real advisoryquarantine.Checker backed by a real,
// populated Store — proving an automated verdict alone (no admin ever
// touched artifactgovernance for this package) is enough to stop a real
// Gateway.Fetch, and that the block correctly reports Source=automated,
// not manual.
func TestGatewayFetch_RealAutomatedQuarantine_BlocksFetch(t *testing.T) {
	qStore := newQuarantineFakeStore()
	_, err := qStore.SetVerdict(context.Background(), "t1", advisoryquarantine.Verdict{
		Ecosystem: "npm", Name: "event-stream", Version: "3.3.6",
		Decision: policy.Quarantine, Reasons: []string{"CVE-2018-XXXX: injected crypto-stealing payload"},
	})
	if err != nil {
		t.Fatalf("SetVerdict: %v", err)
	}
	auto := &advisoryquarantine.Checker{Store: qStore, Entitlement: alwaysLicensedEntitlement{}}

	checker := &compositeBlocklistChecker{manualStore: newGovernanceFakeStore(), autos: []cache.BlocklistChecker{auto}}

	adapter := &gatewayFakeAdapter{}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Blocklist = checker

	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "event-stream", Path: "event-stream-3.3.6.tgz"}

	_, _, err = gw.Fetch(context.Background(), principal, art)
	var blocked *cache.ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected ErrArtifactBlocked for the quarantined version, got %v", err)
	}
	if blocked.Verdict.Decision != policy.Quarantine {
		t.Fatalf("Decision = %v, want %v", blocked.Verdict.Decision, policy.Quarantine)
	}
	if blocked.Verdict.Source != policy.SourceAutomated {
		t.Fatalf("Source = %q, want %q", blocked.Verdict.Source, policy.SourceAutomated)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected upstream never called for a quarantined artifact, got %d calls", adapter.calls)
	}
}
