package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestGet_TwoMirrorsOfOneEcosystemAreAmbiguous(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	keyA := uniqueSlug("mirror-a") + "/npm/left-pad/left-pad-1.0.0.tgz"
	if err := store.RecordCache(ctx, tenant, keyA, art, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	rec, err := store.Get(ctx, tenant, art.Ecosystem, art.Name, art.Version, art.Path)
	if err != nil || rec.StorageKey != keyA {
		t.Fatalf("one match: Get = %+v, %v; want storage key %s", rec, err, keyA)
	}

	keyB := uniqueSlug("mirror-b") + "/npm/left-pad/left-pad-1.0.0.tgz"
	if err := store.RecordCache(ctx, tenant, keyB, art, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, tenant, art.Ecosystem, art.Name, art.Version, art.Path); !errors.Is(err, catalog.ErrAmbiguous) {
		t.Fatalf("two matches: Get err = %v, want ErrAmbiguous", err)
	}

	got, err := store.GetByKey(ctx, tenant, keyB)
	if err != nil || got.StorageKey != keyB || got.Name != art.Name {
		t.Fatalf("GetByKey = %+v, %v", got, err)
	}
	other := newTenant(t, orgStore, tenancyStore)
	if _, err := store.GetByKey(ctx, other, keyB); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("GetByKey from another tenant: err = %v, want ErrNotFound", err)
	}
}

func TestHasAny_PerTenant(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	full := newTenant(t, orgStore, tenancyStore)
	empty := newTenant(t, orgStore, tenancyStore)

	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Version: "2.0.0", Path: "requests-2.0.0.tar.gz"}
	if err := store.RecordCache(ctx, full, uniqueSlug("reg")+"/pypi/requests-2.0.0.tar.gz", art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant string
		want   bool
	}{{full, true}, {empty, false}} {
		got, err := store.HasAny(ctx, tc.tenant)
		if err != nil || got != tc.want {
			t.Errorf("HasAny = %v, %v; want %v", got, err, tc.want)
		}
	}
}
