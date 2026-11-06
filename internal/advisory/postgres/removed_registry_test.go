package postgres_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// A version only a removed registry cached leaves the tenant's advisory list
// and returns when the registry is restored.
func TestStore_ListForTenant_HidesRemovedRegistryFiles(t *testing.T) {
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

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Team", uniqueSlugForTenant("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "advisory.test")
	mirror, err := regs.Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: uniqueSlugForTenant("npm"), DisplayName: "npm", UpstreamURL: "https://upstream.example.com",
	})
	if err != nil {
		t.Fatalf("create mirror: %v", err)
	}

	name := uniqueName(t)
	art := registry.Artifact{Ecosystem: advisory.EcosystemNPM, Name: name, Version: "1.0.0", Path: name + "-1.0.0.tgz"}
	if err := catalogpg.New(database).RecordCache(ctx, tenant.ID, mirror.ID+"/npm/"+name, art, 1, "sha256", "", ""); err != nil {
		t.Fatalf("RecordCache: %v", err)
	}
	store := advisorypg.New(database)
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", json.RawMessage(`[{"id":1,"title":"bad","severity":"high","url":"https://example.test/1"}]`), time.Now()); err != nil {
		t.Fatalf("Set: %v", err)
	}

	listed := func() bool {
		t.Helper()
		page, err := store.ListForTenant(ctx, tenant.ID, advisory.TenantAdvisoryFilter{})
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		for _, r := range page.Rows {
			if r.Name == name {
				return true
			}
		}
		return false
	}

	if !listed() {
		t.Fatal("not listed while the mirror is live")
	}
	if _, err := regs.Remove(ctx, tenant.ID, mirror.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if listed() {
		t.Error("listed after the mirror was removed")
	}
	if _, err := regs.Restore(ctx, tenant.ID, mirror.ID, time.Now()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !listed() {
		t.Error("not listed after the mirror was restored")
	}
}
