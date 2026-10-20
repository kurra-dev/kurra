package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestFirstCachedAt_IsTheEarliestFileOfTheVersionInTheRegistry(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantID := newTenant(t, orgStore, tenancyStore)
	otherTenant := newTenant(t, orgStore, tenancyStore)
	regA, regB := uuid.NewString(), uuid.NewString()
	eco := "go"
	name := "example.com/" + uniqueSlug("mod")

	cache := func(tenant, reg, version, path string) {
		t.Helper()
		art := registry.Artifact{Ecosystem: eco, Name: name, Version: version, Path: path, RegistryID: reg}
		if err := store.RecordCache(ctx, tenant, tenant+"/"+reg+"/"+version+"/"+path, art, 1, "a", "b", "c"); err != nil {
			t.Fatal(err)
		}
	}
	cache(tenantID, regA, "v1.0.0", "mod")
	time.Sleep(20 * time.Millisecond)
	cache(tenantID, regA, "v1.0.0", "zip")
	cache(tenantID, regB, "v1.1.0", "zip")
	cache(otherTenant, regA, "v1.2.0", "zip")
	cache(tenantID, "", "v1.3.0", "zip")

	first, ok, err := store.FirstCachedAt(ctx, tenantID, catalog.FirstCachedQuery{RegistryID: regA, Ecosystem: eco, Name: name, Version: "v1.0.0"})
	if err != nil || !ok {
		t.Fatalf("FirstCachedAt = %v, %v, %v", first, ok, err)
	}
	later, _, _ := store.FirstCachedAt(ctx, tenantID, catalog.FirstCachedQuery{RegistryID: regA, Ecosystem: eco, Name: name, Version: "v1.0.0", PathPrefix: "zip"})
	if !first.Before(later) {
		t.Errorf("the earliest file's time %v should precede the zip's %v", first, later)
	}

	for name2, q := range map[string]struct {
		tenant string
		query  catalog.FirstCachedQuery
	}{
		"another registry":          {tenantID, catalog.FirstCachedQuery{RegistryID: regB, Ecosystem: eco, Name: name, Version: "v1.0.0"}},
		"another tenant":            {otherTenant, catalog.FirstCachedQuery{RegistryID: regA, Ecosystem: eco, Name: name, Version: "v1.0.0"}},
		"another version":           {tenantID, catalog.FirstCachedQuery{RegistryID: regA, Ecosystem: eco, Name: name, Version: "v9.9.9"}},
		"no registry for a mirror":  {tenantID, catalog.FirstCachedQuery{Ecosystem: eco, Name: name, Version: "v1.0.0"}},
		"a path prefix that misses": {tenantID, catalog.FirstCachedQuery{RegistryID: regA, Ecosystem: eco, Name: name, Version: "v1.0.0", PathPrefix: "dists/"}},
	} {
		if _, ok, err := store.FirstCachedAt(ctx, q.tenant, q.query); err != nil || ok {
			t.Errorf("%s: found = %v, err = %v, want not found", name2, ok, err)
		}
	}
	if _, ok, err := store.FirstCachedAt(ctx, tenantID, catalog.FirstCachedQuery{Ecosystem: eco, Name: name, Version: "v1.3.0"}); err != nil || !ok {
		t.Errorf("a file cached with no registry: found = %v, err = %v, want found", ok, err)
	}
}
