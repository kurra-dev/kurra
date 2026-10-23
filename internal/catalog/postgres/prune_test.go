package postgres_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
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

// Only files of a mirror registry of the tenant and ecosystem are listed as
// idle, narrowed by path and by tenant, and a file used since the cutoff is
// not forgotten. Every selection is scoped to the test's own tenants, so rows
// other tests or the dev stack keep in the shared database are never listed or
// touched.
func TestListIdleAndForgetIdle(t *testing.T) {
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
	store := catalogpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacpg.New(database))
	regStore := registriespg.New(database, registries.BaseDomain("registry.example.com"))

	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)
	mirrorFor := func(tenantID string, eco ecosystem.Ecosystem) registries.Registry {
		r, err := regStore.Create(ctx, registries.Registry{
			TenantID: tenantID, Ecosystem: eco, Kind: registries.KindMirror,
			Slug: uniqueSlug("m"), DisplayName: "m", UpstreamURL: "https://upstream.example.com",
		})
		if err != nil {
			t.Fatalf("create mirror: %v", err)
		}
		return r
	}
	mirrorA, mirrorB, rpmMirror := mirrorFor(tenantA, registries.Apt), mirrorFor(tenantB, registries.Apt), mirrorFor(tenantA, registries.RPM)
	hosted, err := regStore.Create(ctx, registries.Registry{TenantID: tenantA, Ecosystem: registries.Apt, Kind: registries.KindHosted, Slug: uniqueSlug("h"), DisplayName: "h"})
	if err != nil {
		t.Fatalf("create hosted: %v", err)
	}

	record := func(tenantID, key, ecosystem, path string, idleFor time.Duration) {
		t.Helper()
		art := registry.Artifact{Ecosystem: ecosystem, Name: "n", Version: "v", Path: path}
		if err := store.RecordCache(ctx, tenantID, key, art, 1, "a", "b", "c"); err != nil {
			t.Fatalf("RecordCache: %v", err)
		}
		if _, err := database.ExecContext(ctx, "UPDATE cached_artifacts SET last_accessed_at = ? WHERE storage_key = ?", time.Now().Add(-idleFor), key); err != nil {
			t.Fatalf("backdate: %v", err)
		}
	}
	const dayLen = 24 * time.Hour
	keyA := func(name string) string { return registries.StoragePrefix(mirrorA.ID) + name }
	record(tenantA, keyA("old-deb"), "apt", "pool/a/a_1_all.deb", 40*dayLen)
	record(tenantA, keyA("old-hash"), "apt", "dists/x/by-hash/SHA256/ab", 5*dayLen)
	record(tenantA, keyA("fresh-deb"), "apt", "pool/a/b_1_all.deb", dayLen)
	record(tenantA, keyA("weird_%name"), "apt", "pool/a/100%_1_all.deb", 40*dayLen)
	record(tenantB, registries.StoragePrefix(mirrorB.ID)+"old-deb", "apt", "pool/a/a_1_all.deb", 40*dayLen)
	record(tenantA, registries.StoragePrefix(hosted.ID)+"old-hosted", "apt", "pool/a/h_1_all.deb", 400*dayLen)
	record(tenantA, registries.StoragePrefix(rpmMirror.ID)+"old-rpm", "rpm", "x.rpm", 400*dayLen)
	record(tenantA, "no-registry-prefix/old", "apt", "pool/a/z_1_all.deb", 400*dayLen)

	list := func(f catalog.IdleFilter) string {
		t.Helper()
		f.Ecosystem = "apt"
		if f.TenantID == "" {
			f.TenantID = tenantA
		}
		f.IdleBefore = time.Now().Add(-3 * dayLen)
		entries, err := store.ListIdle(ctx, f)
		if err != nil {
			t.Fatalf("ListIdle: %v", err)
		}
		var keys []string
		for _, e := range entries {
			keys = append(keys, strings.TrimPrefix(e.StorageKey, registries.StoragePrefix(mirrorA.ID)))
		}
		return strings.Join(keys, ",")
	}

	if got := list(catalog.IdleFilter{}); got != "old-deb,old-hash,weird_%name" {
		t.Fatalf("idle files of the tenant = %q", got)
	}
	if got := list(catalog.IdleFilter{PathContains: "/by-hash/"}); got != "old-hash" {
		t.Fatalf("by-hash only = %q", got)
	}
	if got := list(catalog.IdleFilter{PathExcludes: "/by-hash/"}); got != "old-deb,weird_%name" {
		t.Fatalf("without by-hash = %q", got)
	}
	// LIKE wildcards in the filter text are literal.
	if got := list(catalog.IdleFilter{PathContains: "100%_"}); got != "weird_%name" {
		t.Fatalf("percent in the filter = %q", got)
	}
	if got := list(catalog.IdleFilter{PathContains: "1%"}); got != "" {
		t.Fatalf("a wildcard matched = %q", got)
	}
	if got := list(catalog.IdleFilter{Limit: 1}); got != "old-deb" {
		t.Fatalf("first page = %q", got)
	}
	if got := list(catalog.IdleFilter{Limit: 1, AfterKey: keyA("old-deb")}); got != "old-hash" {
		t.Fatalf("second page = %q", got)
	}
	// Another tenant's files are only listed for that tenant.
	other, err := store.ListIdle(ctx, catalog.IdleFilter{TenantID: tenantB, Ecosystem: "apt", IdleBefore: time.Now().Add(-3 * dayLen)})
	if err != nil || len(other) != 1 || other[0].TenantID != tenantB {
		t.Fatalf("tenant B's idle files = %+v, err = %v", other, err)
	}
	if _, err := store.ListIdle(ctx, catalog.IdleFilter{IdleBefore: time.Now()}); err == nil {
		t.Fatal("a listing without an ecosystem should fail")
	}

	// Forgetting removes the row, but not one used after the cutoff.
	cutoff := time.Now().Add(-3 * dayLen)
	if err := store.ForgetIdle(ctx, keyA("old-deb"), cutoff); err != nil {
		t.Fatal(err)
	}
	if err := store.ForgetIdle(ctx, keyA("fresh-deb"), cutoff); err != nil {
		t.Fatal(err)
	}
	if got := list(catalog.IdleFilter{}); got != "old-hash,weird_%name" {
		t.Fatalf("after forgetting old-deb = %q", got)
	}
	var fresh int
	if err := database.NewSelect().TableExpr("cached_artifacts").ColumnExpr("count(*)").Where("storage_key = ?", keyA("fresh-deb")).Scan(ctx, &fresh); err != nil || fresh != 1 {
		t.Fatalf("a file used since the cutoff was forgotten (rows = %d, err = %v)", fresh, err)
	}
}
