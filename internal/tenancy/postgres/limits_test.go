package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// New organizations and tenants must carry the column defaults (1 and 1),
// not the Go zero value, which the quota checks read as unlimited.
func TestCreate_DefaultLimits(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	o, err := orgStore.CreateOrganization(ctx, "Limits")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if o.MaxTenants != 1 {
		t.Errorf("CreateOrganization: MaxTenants = %d, want 1", o.MaxTenants)
	}
	tn, err := tenancyStore.CreateTenant(ctx, o.ID, "Team", uniqueSlug("limits"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if tn.MaxUpstreams != 1 {
		t.Errorf("CreateTenant: MaxUpstreams = %d, want 1", tn.MaxUpstreams)
	}

	got, err := tenancyStore.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Provisioned", TenantName: "Team", TenantSlug: uniqueSlug("limits"),
	})
	if err != nil {
		t.Fatalf("ProvisionOrganization: %v", err)
	}
	if got.Organization.MaxTenants != 1 || got.Tenant.MaxUpstreams != 1 {
		t.Errorf("ProvisionOrganization: MaxTenants = %d, MaxUpstreams = %d, want 1 and 1",
			got.Organization.MaxTenants, got.Tenant.MaxUpstreams)
	}
}
