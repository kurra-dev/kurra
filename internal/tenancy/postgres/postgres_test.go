package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func connectAndMigrate(t *testing.T) (*orgpg.Store, *tenancypg.Store) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	return orgpg.New(database), tenancypg.New(database, rbacStore)
}

// TestTenantCRUD exercises tenancy.Store's Update/Delete lifecycle and
// the slug-reuse-after-delete this plan's partial unique index exists
// for, mirroring internal/org/postgres's TestOrganizationCRUD.
func TestTenantCRUD(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	slug := uniqueSlug("tenant")
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	renamed, err := tenancyStore.UpdateTenant(ctx, tenant.ID, "Platform Team (renamed)")
	if err != nil {
		t.Fatalf("UpdateTenant: %v", err)
	}
	if renamed.Name != "Platform Team (renamed)" || renamed.Slug != slug {
		t.Fatalf("UpdateTenant: got %+v, want name updated, slug unchanged (%q)", renamed, slug)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}
	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("DeleteTenant (already deleted): got %v, want tenancy.ErrNotFound", err)
	}
	if _, err := tenancyStore.GetTenant(ctx, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetTenant (deleted): got %v, want tenancy.ErrNotFound", err)
	}

	reborn, err := tenancyStore.CreateTenant(ctx, organization.ID, "Platform Team II", slug)
	if err != nil {
		t.Fatalf("CreateTenant (slug reuse after delete): %v", err)
	}
	if reborn.Slug != slug {
		t.Fatalf("CreateTenant (slug reuse): got slug %q, want %q", reborn.Slug, slug)
	}
}

// TestDeleteOrganization_CascadesToTenants confirms
// org.Store.DeleteOrganization's soft-delete cascade: every tenant under
// a deleted organization becomes unreachable via GetTenant too, without
// a separate DeleteTenant call per tenant.
func TestDeleteOrganization_CascadesToTenants(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenantA, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team A", uniqueSlug("tenant-a"))
	if err != nil {
		t.Fatalf("CreateTenant A: %v", err)
	}
	tenantB, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team B", uniqueSlug("tenant-b"))
	if err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	if err := orgStore.DeleteOrganization(ctx, organization.ID); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}

	for name, id := range map[string]string{"A": tenantA.ID, "B": tenantB.ID} {
		if _, err := tenancyStore.GetTenant(ctx, id); !errors.Is(err, tenancy.ErrNotFound) {
			t.Fatalf("GetTenant %s after org delete: got %v, want tenancy.ErrNotFound", name, err)
		}
	}
	if n, err := tenancyStore.CountTenantsForOrg(ctx, organization.ID); err != nil || n != 0 {
		t.Fatalf("CountTenantsForOrg after cascade: got (%d, %v), want (0, nil)", n, err)
	}
}

// TestListOrganizationsForUser confirms the member-scoped listing query:
// a user only ever sees organizations reachable through one of their own
// live tenant memberships, and a soft-deleted organization drops out of
// the list even if the membership row itself still exists.
func TestListOrganizationsForUser(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	orgA, err := orgStore.CreateOrganization(ctx, "Org A", uniqueSlug("org-a"))
	if err != nil {
		t.Fatalf("CreateOrganization A: %v", err)
	}
	orgB, err := orgStore.CreateOrganization(ctx, "Org B", uniqueSlug("org-b"))
	if err != nil {
		t.Fatalf("CreateOrganization B: %v", err)
	}
	tenantA, err := tenancyStore.CreateTenant(ctx, orgA.ID, "Tenant A", uniqueSlug("tenant-a"))
	if err != nil {
		t.Fatalf("CreateTenant A: %v", err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, orgB.ID, "Tenant B", uniqueSlug("tenant-b")); err != nil {
		t.Fatalf("CreateTenant B: %v", err)
	}

	user, err := tenancyStore.CreateUser(ctx, tenantA.ID, "member@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenantA.ID, tenancy.RoleMember); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	orgs, err := tenancyStore.ListOrganizationsForUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListOrganizationsForUser: %v", err)
	}
	if len(orgs) != 1 || orgs[0].ID != orgA.ID {
		t.Fatalf("ListOrganizationsForUser: got %+v, want exactly [org A]", orgs)
	}

	if orgs, err := tenancyStore.ListOrganizationsForUser(ctx, ""); err != nil || orgs != nil {
		t.Fatalf("ListOrganizationsForUser(\"\"): got (%+v, %v), want (nil, nil)", orgs, err)
	}

	if err := orgStore.DeleteOrganization(ctx, orgA.ID); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}
	orgs, err = tenancyStore.ListOrganizationsForUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListOrganizationsForUser (after org delete): %v", err)
	}
	if len(orgs) != 0 {
		t.Fatalf("ListOrganizationsForUser (after org delete): got %+v, want empty", orgs)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
