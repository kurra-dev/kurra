package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// The migration drops the catalog rows of a registry whose purge finished, and
// keeps those of a registry whose purge has not, of a live registry and of
// another tenant, and can run again.
func TestForgetPurgedRegistryCatalogMigration(t *testing.T) {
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
	up, err := os.ReadFile("migrations/20261027120000_forget_purged_registry_catalog.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatal(err)
	}
	other, err := tenants.CreateTenant(ctx, organization.ID, "Other", uniqueSlug())
	if err != nil {
		t.Fatal(err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	registry := func(slug, state string, contentDeleted bool) string {
		t.Helper()
		var id string
		q := `INSERT INTO registries (tenant_id, ecosystem, kind, addressing, slug, display_name, strict_mode, state, deleted_at, purged_at, content_deleted_at)
		      VALUES (?, 'npm', 'hosted', 'path', ?, ?, true, ?,
		              CASE WHEN ? = 'active' THEN NULL ELSE now() END,
		              CASE WHEN ? = 'purged' THEN now() END,
		              CASE WHEN ? THEN now() END)
		      RETURNING id`
		if err := database.NewRaw(q, tenant.ID, slug+uniqueSlug(), slug, state, state, state, contentDeleted).Scan(ctx, &id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	cached := func(tenantID, storageKey string) {
		exec(`INSERT INTO cached_artifacts (tenant_id, storage_key, ecosystem, name, version, path, size_bytes, sha256, sha1, sri)
		      VALUES (?, ?, 'npm-published', 'left-pad', '', 'f', 1, '', '', '')`, tenantID, storageKey)
	}
	purged := registry("purged", "purged", true)
	unfinished := registry("unfinished", "purged", false)
	live := registry("live", "active", false)
	cached(tenant.ID, purged+"/npm/a.tgz")
	cached(tenant.ID, purged+"/npm/b.tgz")
	cached(tenant.ID, unfinished+"/npm/a.tgz")
	cached(tenant.ID, live+"/npm/a.tgz")
	// A row of another tenant is not the purged registry's, whatever its key.
	cached(other.ID, purged+"/npm/theirs.tgz")

	want := map[string]int{tenant.ID: 2, other.ID: 1}
	for range 2 {
		exec(string(up))

		for tenantID, n := range want {
			var got int
			if err := database.NewRaw(`SELECT count(*) FROM cached_artifacts WHERE tenant_id = ?`, tenantID).Scan(ctx, &got); err != nil {
				t.Fatal(err)
			}
			if got != n {
				t.Errorf("tenant %s has %d rows, want %d", tenantID, got, n)
			}
		}
		var gone int
		if err := database.NewRaw(`SELECT count(*) FROM cached_artifacts WHERE tenant_id = ? AND starts_with(storage_key, ?)`, tenant.ID, purged+"/").Scan(ctx, &gone); err != nil {
			t.Fatal(err)
		}
		if gone != 0 {
			t.Errorf("%d rows of the purged registry remain", gone)
		}
	}
}
