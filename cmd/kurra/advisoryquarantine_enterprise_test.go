//go:build enterprise

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/advisoryquarantine"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeOnChangeCatalogReader is a catalog.Reader double exercising only
// ListTenantsForVersion — embedding the nil interface means any other
// method panics on use, same posture as cmd/kurra/github_auth_test.go's
// stubTenancy.
type fakeOnChangeCatalogReader struct {
	catalog.Reader
	pages []catalog.TenantsForVersionPage // served in order, one per call
	err   error
	calls []catalog.DistinctVersionFilter // one entry per call, for asserting cursor pass-through
}

func (f *fakeOnChangeCatalogReader) ListTenantsForVersion(ctx context.Context, ecosystem, name, version string, filter catalog.DistinctVersionFilter) (catalog.TenantsForVersionPage, error) {
	f.calls = append(f.calls, filter)
	if f.err != nil {
		return catalog.TenantsForVersionPage{}, f.err
	}
	page := f.pages[len(f.calls)-1]
	return page, nil
}

// fakeOnChangeTenancyStore is a tenancy.Store double exercising only
// GetTenant.
type fakeOnChangeTenancyStore struct {
	tenancy.Store
	orgByTenant map[string]string
	errByTenant map[string]error
	calls       []string
}

func (f *fakeOnChangeTenancyStore) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	f.calls = append(f.calls, id)
	if err, ok := f.errByTenant[id]; ok {
		return tenancy.Tenant{}, err
	}
	orgID, ok := f.orgByTenant[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return tenancy.Tenant{ID: id, OrganizationID: orgID}, nil
}

// fakeQuarantineEntitlement records every organizationID HasFeature was
// called with, in call order — Evaluate always calls this first, so
// correlating this slice's order against fakeQuarantineStore.calls'
// order recovers each Evaluate call's (orgID, tenantID) pair, since the
// fan-out closure evaluates tenants strictly sequentially (no
// concurrency).
type fakeQuarantineEntitlement struct {
	orgIDs []string
}

func (f *fakeQuarantineEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (f *fakeQuarantineEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	f.orgIDs = append(f.orgIDs, organizationID)
	// Unlicensed: Evaluate fails open to a policy.Allow verdict right
	// after this call, but — critically — still reaches Store.SetVerdict
	// in every case (see Evaluator.Evaluate's doc), which is what this
	// test suite uses as its "Evaluate was called for this tenant" signal.
	return false, nil
}

var _ entitlement.Checker = (*fakeQuarantineEntitlement)(nil)

// fakeQuarantineStore is an advisoryquarantine.Store double exercising
// only SetVerdict (the one method Evaluate always calls, regardless of
// which fail-open branch it takes).
type fakeQuarantineStore struct {
	calls       []string // tenantIDs, in call order
	errByTenant map[string]error
}

func (f *fakeQuarantineStore) SetVerdict(ctx context.Context, tenantID string, v advisoryquarantine.Verdict) (advisoryquarantine.Verdict, error) {
	f.calls = append(f.calls, tenantID)
	if err, ok := f.errByTenant[tenantID]; ok {
		return advisoryquarantine.Verdict{}, err
	}
	return v, nil
}

func (f *fakeQuarantineStore) GetVerdict(ctx context.Context, tenantID string, art registry.Artifact) (advisoryquarantine.Verdict, bool, error) {
	panic("not used by newAdvisoryQuarantineOnChange")
}

func (f *fakeQuarantineStore) ListVerdicts(ctx context.Context, tenantID string) ([]advisoryquarantine.Verdict, error) {
	panic("not used by newAdvisoryQuarantineOnChange")
}

// fakeQuarantineSettings is a SettingsResolver double — never actually
// invoked in these tests, since fakeQuarantineEntitlement always reports
// unlicensed and Evaluate returns before ever calling Settings in that
// case (see Evaluator.Evaluate's doc).
type fakeQuarantineSettings struct{}

func (fakeQuarantineSettings) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	return nil, nil
}

func TestNewAdvisoryQuarantineOnChange_FansOutToEveryAffectedTenant(t *testing.T) {
	reader := &fakeOnChangeCatalogReader{
		pages: []catalog.TenantsForVersionPage{
			{TenantIDs: []string{"t1", "t2"}, NextCursor: "page2", HasMore: true},
			{TenantIDs: []string{"t3"}, HasMore: false},
		},
	}
	tenants := &fakeOnChangeTenancyStore{
		orgByTenant: map[string]string{"t1": "org1", "t2": "org2", "t3": "org3"},
	}
	entitlementChecker := &fakeQuarantineEntitlement{}
	store := &fakeQuarantineStore{}
	evaluator := &advisoryquarantine.Evaluator{Store: store, Settings: fakeQuarantineSettings{}, Entitlement: entitlementChecker}

	onChange := newAdvisoryQuarantineOnChange(reader, tenants, evaluator, testLogger())
	onChange(context.Background(), "npm", advisory.NameVersion{Name: "left-pad", Version: "1.3.0"}, true, json.RawMessage(`[]`), json.RawMessage(`[{"id":1}]`))

	// Every affected tenant (t1, t2, t3) got exactly one Evaluate call —
	// Store.SetVerdict is the observable signal (see fakeQuarantineStore's
	// doc).
	if len(store.calls) != 3 {
		t.Fatalf("expected 3 Evaluate calls (one per affected tenant), got %d: %v", len(store.calls), store.calls)
	}
	wantTenants := []string{"t1", "t2", "t3"}
	for i, want := range wantTenants {
		if store.calls[i] != want {
			t.Fatalf("call %d: tenant = %q, want %q", i, store.calls[i], want)
		}
	}

	// Each call's (orgID, tenantID) pair is correct — orgIDs recorded in
	// the same order as tenantIDs, since the fan-out is sequential.
	wantOrgs := []string{"org1", "org2", "org3"}
	if len(entitlementChecker.orgIDs) != 3 {
		t.Fatalf("expected 3 HasFeature calls, got %d: %v", len(entitlementChecker.orgIDs), entitlementChecker.orgIDs)
	}
	for i, want := range wantOrgs {
		if entitlementChecker.orgIDs[i] != want {
			t.Fatalf("call %d: orgID = %q, want %q", i, entitlementChecker.orgIDs[i], want)
		}
	}

	// Pagination: the second ListTenantsForVersion call must carry the
	// first page's NextCursor.
	if len(reader.calls) != 2 {
		t.Fatalf("expected 2 ListTenantsForVersion calls (2 pages), got %d", len(reader.calls))
	}
	if reader.calls[0].Cursor != "" {
		t.Fatalf("expected the first page's cursor to be empty, got %q", reader.calls[0].Cursor)
	}
	if reader.calls[1].Cursor != "page2" {
		t.Fatalf("expected the second page's cursor to be %q (from the first page's NextCursor), got %q", "page2", reader.calls[1].Cursor)
	}
}

func TestNewAdvisoryQuarantineOnChange_UnaffectedTenantNeverEvaluated(t *testing.T) {
	reader := &fakeOnChangeCatalogReader{
		pages: []catalog.TenantsForVersionPage{
			{TenantIDs: []string{"t1"}, HasMore: false},
		},
	}
	tenants := &fakeOnChangeTenancyStore{
		orgByTenant: map[string]string{"t1": "org1", "t-unaffected": "org-unaffected"},
	}
	entitlementChecker := &fakeQuarantineEntitlement{}
	store := &fakeQuarantineStore{}
	evaluator := &advisoryquarantine.Evaluator{Store: store, Settings: fakeQuarantineSettings{}, Entitlement: entitlementChecker}

	onChange := newAdvisoryQuarantineOnChange(reader, tenants, evaluator, testLogger())
	onChange(context.Background(), "npm", advisory.NameVersion{Name: "left-pad", Version: "1.3.0"}, false, nil, json.RawMessage(`[]`))

	if len(store.calls) != 1 || store.calls[0] != "t1" {
		t.Fatalf("expected exactly one Evaluate call, for t1 only, got %v", store.calls)
	}
	for _, tenantID := range tenants.calls {
		if tenantID == "t-unaffected" {
			t.Fatalf("expected t-unaffected to never be looked up, it wasn't in ListTenantsForVersion's result")
		}
	}
}

func TestNewAdvisoryQuarantineOnChange_OneTenantFailureDoesNotStopOthers(t *testing.T) {
	reader := &fakeOnChangeCatalogReader{
		pages: []catalog.TenantsForVersionPage{
			{TenantIDs: []string{"t1", "t2", "t3"}, HasMore: false},
		},
	}
	tenants := &fakeOnChangeTenancyStore{
		orgByTenant: map[string]string{"t1": "org1", "t3": "org3"},
		errByTenant: map[string]error{"t2": errors.New("tenancy lookup exploded")}, // t2 fails to resolve its org
	}
	entitlementChecker := &fakeQuarantineEntitlement{}
	store := &fakeQuarantineStore{
		errByTenant: map[string]error{"t3": errors.New("store write exploded")}, // t3's own Evaluate call fails inside Store
	}
	evaluator := &advisoryquarantine.Evaluator{Store: store, Settings: fakeQuarantineSettings{}, Entitlement: entitlementChecker}

	onChange := newAdvisoryQuarantineOnChange(reader, tenants, evaluator, testLogger())
	onChange(context.Background(), "npm", advisory.NameVersion{Name: "left-pad", Version: "1.3.0"}, false, nil, json.RawMessage(`[]`))

	// t1 must still succeed despite t2's tenancy lookup failure and t3's
	// Store failure — neither aborts the fan-out for the others.
	foundT1 := false
	for _, tenantID := range store.calls {
		if tenantID == "t1" {
			foundT1 = true
		}
		if tenantID == "t2" {
			t.Fatalf("t2 should never reach Store.SetVerdict — its tenancy lookup failed first")
		}
	}
	if !foundT1 {
		t.Fatalf("expected t1 to still be evaluated despite t2/t3 failing, got calls: %v", store.calls)
	}
	// t3 was attempted (its org resolved fine) even though its own Store
	// write errored — the error is logged and swallowed, not propagated.
	foundT3Attempt := false
	for _, tenantID := range store.calls {
		if tenantID == "t3" {
			foundT3Attempt = true
		}
	}
	if !foundT3Attempt {
		t.Fatalf("expected t3's Evaluate to still be attempted (and fail inside Store), got calls: %v", store.calls)
	}
}
