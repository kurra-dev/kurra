package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// The database is shared with every other test, so these cannot count exact
// slots; a ceiling of 1 is always full once the test has made a tenant, and
// a very high one never is. The exact admission count is in planlimit's tests.
const roomy = 1 << 30

func TestCreateTenantWithinLimit_DeploymentCeilingSpansOrganizations(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	first, err := orgStore.CreateOrganization(ctx, "First")
	if err != nil {
		t.Fatal(err)
	}
	second, err := orgStore.CreateOrganization(ctx, "Second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, first.ID, "Existing", uniqueSlug("dep")); err != nil {
		t.Fatal(err)
	}

	// The second organization has no tenant of its own, and is still refused:
	// the ceiling counts the whole deployment.
	var le *planlimit.Error
	_, err = tenancyStore.CreateTenantWithinLimit(ctx, second.ID, "New", uniqueSlug("dep"), tenancy.TenantLimits{Deployment: 1})
	if !errors.As(err, &le) || le.Resource != planlimit.DeploymentTenants || le.Limit != 1 || le.Used < 1 {
		t.Fatalf("over the deployment ceiling: %v, want *planlimit.Error{deployment_tenants}", err)
	}
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, second.ID, "New", uniqueSlug("dep"), tenancy.TenantLimits{Deployment: roomy}); err != nil {
		t.Fatalf("under the deployment ceiling: %v", err)
	}

	// Both ceilings apply; the organization's own is still enforced.
	_, err = tenancyStore.CreateTenantWithinLimit(ctx, second.ID, "Again", uniqueSlug("dep"), tenancy.TenantLimits{Organization: 1, Deployment: roomy})
	if !errors.As(err, &le) || le.Resource != planlimit.Tenants {
		t.Fatalf("over the organization ceiling: %v, want *planlimit.Error{tenants}", err)
	}
}

func TestRestoreTenantWithinLimit_DeploymentCeiling(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	o, err := orgStore.CreateOrganization(ctx, "Restore")
	if err != nil {
		t.Fatal(err)
	}
	removed, err := tenancyStore.CreateTenant(ctx, o.ID, "Gone", uniqueSlug("gone"))
	if err != nil {
		t.Fatal(err)
	}
	if err := tenancyStore.DeleteTenant(ctx, removed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, o.ID, "Live", uniqueSlug("live")); err != nil {
		t.Fatal(err)
	}

	var le *planlimit.Error
	_, err = tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, removed.ID, tenancy.TenantLimits{Deployment: 1})
	if !errors.As(err, &le) || le.Resource != planlimit.DeploymentTenants {
		t.Fatalf("over the deployment ceiling: %v, want *planlimit.Error{deployment_tenants}", err)
	}
	if _, err := tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, removed.ID, tenancy.TenantLimits{Deployment: roomy}); err != nil {
		t.Fatalf("under the deployment ceiling: %v", err)
	}
}

func TestProvisionOrganization_DeploymentCeiling(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	o, err := orgStore.CreateOrganization(ctx, "Existing")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, o.ID, "Team", uniqueSlug("dep")); err != nil {
		t.Fatal(err)
	}

	refusedSlug := uniqueSlug("refused")
	var le *planlimit.Error
	_, err = tenancyStore.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Refused", TenantName: "Team", TenantSlug: refusedSlug, MaxDeploymentTenants: 1,
	})
	if !errors.As(err, &le) || le.Resource != planlimit.DeploymentTenants {
		t.Fatalf("over the deployment ceiling: %v, want *planlimit.Error{deployment_tenants}", err)
	}
	if _, err := tenancyStore.GetTenantBySlug(ctx, refusedSlug); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("a refused organization left its tenant behind: %v", err)
	}

	for _, max := range []int{0, roomy} {
		if _, err := tenancyStore.ProvisionOrganization(ctx, tenancy.NewOrganization{
			Name: "Admitted", TenantName: "Team", TenantSlug: uniqueSlug("admitted"), MaxDeploymentTenants: max,
		}); err != nil {
			t.Fatalf("MaxDeploymentTenants %d: %v", max, err)
		}
	}
}
