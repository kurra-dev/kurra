package postgres_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
)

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
