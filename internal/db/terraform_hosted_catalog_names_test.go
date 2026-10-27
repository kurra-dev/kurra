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

// The migration files a hosted Terraform module or provider under the
// terraform-published ecosystem with the name a mirror gives it, leaves a
// mirror's rows and other ecosystems alone, and can run again.
func TestTerraformHostedCatalogNamesMigration(t *testing.T) {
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
	up, err := os.ReadFile("migrations/20261027110000_terraform_hosted_catalog_names.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatal(err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	cached := func(key, eco, name string) {
		exec(`INSERT INTO cached_artifacts (tenant_id, storage_key, ecosystem, name, version, path, size_bytes, sha256, sha1, sri)
		      VALUES (?, ?, ?, ?, '1.0.0', 'f', 1, '', '', '')`, tenant.ID, tenant.ID+"/"+key, eco, name)
	}
	cached("k/module", "terraform-modules-published", "acme/vpc/aws")
	cached("k/provider", "terraform-providers-published", "acme/lib")
	cached("k/mirror", "terraform", "providers/hashicorp/aws")
	cached("k/npm", "npm-published", "acme/lib")

	type row struct{ Ecosystem, Name string }
	want := []row{
		{"npm-published", "acme/lib"},
		{"terraform-published", "modules/acme/vpc/aws"},
		{"terraform-published", "providers/acme/lib"},
		{"terraform", "providers/hashicorp/aws"},
	}
	for range 2 {
		exec(string(up))

		var got []row
		if err := database.NewRaw(`SELECT ecosystem, name FROM cached_artifacts WHERE tenant_id = ? ORDER BY name`, tenant.ID).Scan(ctx, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Fatalf("cached_artifacts = %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("cached_artifacts[%d] = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
}
