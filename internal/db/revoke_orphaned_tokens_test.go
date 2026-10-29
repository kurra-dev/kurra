package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// The migration revokes the live tokens left with neither a user nor a
// service principal, keeps the bootstrap token, owned tokens and service
// principals' tokens, and can run again.
func TestRevokeOrphanedTokensMigration(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	up, err := os.ReadFile("migrations/20261029100000_revoke_orphaned_tokens.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}

	rbacStore := rbacpg.New(database)
	tenants := tenancypg.New(database, rbacStore)
	tokens := authpg.New(database, rbacStore)
	created, err := tenants.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Acme", TenantSlug: uniqueSlug(), OwnerEmail: uniqueSlug() + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	tenantID := created.Tenant.ID
	mint := func(name, owner string) string {
		t.Helper()
		tok, err := tokens.CreateToken(ctx, tenantID, name, tenancy.RoleAdmin, owner)
		if err != nil {
			t.Fatal(err)
		}
		return tok.ID
	}
	orphaned := mint("ci", "")
	bootstrap := mint(auth.BootstrapTokenName, "")
	owned := mint("ci", created.Owner.ID)
	role, err := rbacStore.ResolveRoleForTenant(ctx, tenantID, string(tenancy.RolePublisher))
	if err != nil {
		t.Fatal(err)
	}
	sp, err := tokens.CreateServicePrincipal(ctx, tenantID, "deploy", "", role.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	spTok, err := tokens.CreateServicePrincipalToken(ctx, tenantID, sp.ID, "deploy", nil,
		auth.TokenScope{Permissions: []string{string(rbac.PermissionNPMPull)}, RegistryScope: auth.RegistryScopeAll})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{orphaned: false, bootstrap: true, owned: true, spTok.ID: true}
	for range 2 {
		if _, err := database.ExecContext(ctx, string(up)); err != nil {
			t.Fatal(err)
		}
		for id, live := range want {
			var got bool
			if err := database.NewRaw("SELECT revoked_at IS NULL FROM api_tokens WHERE id = ?", id).Scan(ctx, &got); err != nil {
				t.Fatal(err)
			}
			if got != live {
				t.Errorf("token %s live = %v, want %v", id, got, live)
			}
		}
	}
}
