package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/internal/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/policy"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// benchConnectAndMigrate is connectAndMigrate's *testing.B twin (see that
// helper's doc in postgres_test.go) — duplicated rather than shared since
// *testing.T and *testing.B don't share an interface it could be written
// against without losing t.Helper()/t.Fatalf() ergonomics on the test side.
func benchConnectAndMigrate(b *testing.B) (*artifactgovernancepg.Store, string) {
	b.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		b.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { database.Close() })

	if err := db.Migrate(ctx, database); err != nil {
		b.Fatalf("migrate: %v", err)
	}

	orgStore := orgpg.New(database)
	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)

	slug := "ag-bench-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	organization, err := orgStore.CreateOrganization(ctx, "Bench Co")
	if err != nil {
		b.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Bench Co", slug)
	if err != nil {
		b.Fatalf("CreateTenant: %v", err)
	}

	return artifactgovernancepg.New(database), tenant.ID
}

// BenchmarkStore_GetOverride_Miss measures the real Postgres round trip
// paid by cache.BlocklistChecker on every Gateway.Fetch call (cache hit or
// miss alike), via the governance composite blocklist. No override row exists for this (ecosystem, name, version) — the overwhelming
// common case, since manual admin overrides are rare — so this is an
// index-only lookup returning zero rows, as cheap as this query gets.
func BenchmarkStore_GetOverride_Miss(b *testing.B) {
	store, tenantID := benchConnectAndMigrate(b)
	ctx := context.Background()
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0"}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.GetOverride(ctx, tenantID, art); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkStore_PackageOverrides is what a hosted listing pays on a miss of
// the listing cache: one read of the package's overrides, then a resolution
// per listed version in memory. "none" is the usual package with no override,
// "some" one with a whole-package row and a few version rows.
func BenchmarkStore_PackageOverrides(b *testing.B) {
	store, tenantID := benchConnectAndMigrate(b)
	ctx := context.Background()
	for i := range 5 {
		if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
			Ecosystem: "npm", Name: "some", Version: "1.0." + strconv.Itoa(i), Decision: policy.Block, Reason: "bench",
		}); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "npm", Name: "some", Decision: policy.Allow, Reason: "bench"}); err != nil {
		b.Fatal(err)
	}
	versions := make([]string, 500)
	for i := range versions {
		versions[i] = "1.0." + strconv.Itoa(i)
	}
	for _, name := range []string{"none", "some"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				overrides, err := store.PackageOverrides(ctx, tenantID, "npm", name, false)
				if err != nil {
					b.Fatal(err)
				}
				for _, v := range versions {
					artifactgovernance.ResolveOverride(overrides, "npm", name, v)
				}
			}
		})
	}
}
