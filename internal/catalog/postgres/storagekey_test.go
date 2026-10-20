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

// A Go module's catalog row is named by its own spelling: caching the object
// again renames a row an older replica wrote under the escaped one. Another
// ecosystem's row keeps its name.
func TestRecordCache_RenamesAGoRowToTheModulesOwnSpelling(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)

	goKey := uniqueSlug("reg") + "/go/github.com/!azure/x/v1.0.0-!r!c1/zip"
	escaped := registry.Artifact{Ecosystem: "go", Name: "github.com/!azure/x", Version: "v1.0.0-!r!c1", Path: "zip"}
	own := registry.Artifact{Ecosystem: "go", Name: "github.com/Azure/x", Version: "v1.0.0-RC1", Path: "zip"}
	if err := store.RecordCache(ctx, tenant, goKey, escaped, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordCache(ctx, tenant, goKey, own, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	rec, err := store.GetByKey(ctx, tenant, goKey)
	if err != nil || rec.Name != own.Name || rec.Version != own.Version {
		t.Fatalf("go row = %+v, %v; want %q %q", rec, err, own.Name, own.Version)
	}

	npmKey := uniqueSlug("reg") + "/npm/a/a-1.0.0.tgz"
	if err := store.RecordCache(ctx, tenant, npmKey, registry.Artifact{Ecosystem: "npm", Name: "a", Version: "1.0.0", Path: "a-1.0.0.tgz"}, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordCache(ctx, tenant, npmKey, registry.Artifact{Ecosystem: "npm", Name: "other", Version: "9.9.9", Path: "a-1.0.0.tgz"}, 10, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if rec, err := store.GetByKey(ctx, tenant, npmKey); err != nil || rec.Name != "a" || rec.Version != "1.0.0" {
		t.Fatalf("npm row = %+v, %v; want it unchanged", rec, err)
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
