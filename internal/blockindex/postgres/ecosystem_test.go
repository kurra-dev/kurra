package postgres_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
)

// A scan refusal can be stored, found as an open entry, and resolved when the
// file later passes.
func TestStore_ScanGate(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID := newTenant()
	ev := blockindex.Event{TenantID: tenantID, Ecosystem: "npm", Name: "scanned", Version: "1.0.0", Path: "scanned-1.0.0.tgz", Gate: policy.GateScan, Decision: policy.Block, Reasons: []string{"critical finding"}}
	if err := store.Upsert(ctx, ev, 1, time.Now()); err != nil {
		t.Fatalf("a scan refusal could not be stored: %v", err)
	}
	page, err := store.List(ctx, tenantID, blockindex.Filter{})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Gate != policy.GateScan || page.Entries[0].Status != blockindex.StatusActive {
		t.Fatalf("List = %+v, %v", page.Entries, err)
	}
	if err := store.Resolve(ctx, tenantID, "npm", "scanned", "1.0.0", []string{policy.GateScan}); err != nil {
		t.Fatal(err)
	}
	page, _ = store.List(ctx, tenantID, blockindex.Filter{})
	if len(page.Entries) != 1 || page.Entries[0].Status != blockindex.StatusResolved {
		t.Fatalf("after Resolve: %+v", page.Entries)
	}
}

// A repository index asks once for every refused version in an ecosystem:
// active ones from the gates listings honour, for this tenant only.
func TestStore_ActiveVersionsByEcosystem(t *testing.T) {
	store, _, newTenant := setup(t)
	ctx := context.Background()
	tenantID, otherTenant := newTenant(), newTenant()
	for _, ev := range []blockindex.Event{
		{TenantID: tenantID, Ecosystem: "helm", Name: "nginx", Version: "1.1.0", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "helm", Name: "redis", Version: "7.0.0", Gate: policy.GateLicense, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "helm", Name: "nginx", Version: "1.3.0", Gate: policy.GateMinAge, Decision: policy.Block},
		{TenantID: tenantID, Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Gate: policy.GateAdvisory, Decision: policy.Block},
		{TenantID: otherTenant, Ecosystem: "helm", Name: "nginx", Version: "9.9.9", Gate: policy.GateAdvisory, Decision: policy.Block},
	} {
		if err := store.Upsert(ctx, ev, 1, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.ActiveVersionsByEcosystem(ctx, tenantID, "helm")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range got {
		keys = append(keys, r.Name+"@"+r.Version)
	}
	sort.Strings(keys)
	if len(keys) != 2 || keys[0] != "nginx@1.1.0" || keys[1] != "redis@7.0.0" {
		t.Fatalf("ActiveVersionsByEcosystem = %v; want nginx@1.1.0 and redis@7.0.0 only", keys)
	}
}
