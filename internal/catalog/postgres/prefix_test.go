package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestForgetPrefix_ScopedToTenantAndPrefix(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	reg := uniqueSlug("reg")
	art := registry.Artifact{Ecosystem: "npm", Name: "left_pad", Version: "1.0.0", Path: "left_pad-1.0.0.tgz"}
	for tenant, key := range map[string]string{
		tenantA: reg + "/npm/left_pad/a.tgz",
		tenantB: reg + "-b/npm/left_pad/b.tgz",
	} {
		if err := store.RecordCache(ctx, tenant, key, art, 1, "a", "b", "c"); err != nil {
			t.Fatal(err)
		}
	}
	// Same registry id, different tenant: not this tenant's to forget.
	if err := store.RecordCache(ctx, tenantB, reg+"/npm/left_pad/theirs.tgz", art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	// A lookalike prefix shares the id as a string but not as a path.
	if err := store.RecordCache(ctx, tenantA, reg+"0/npm/left_pad/lookalike.tgz", art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}

	n, err := store.ForgetPrefix(ctx, tenantA, reg+"/")
	if err != nil || n != 1 {
		t.Fatalf("ForgetPrefix = %d, %v; want 1", n, err)
	}
	for _, tc := range []struct {
		tenant, prefix string
		want           bool
	}{
		{tenantA, reg + "/", false},
		{tenantA, reg + "0/", true},
		{tenantB, reg + "/", true},
		{tenantB, reg + "-b/", true},
	} {
		if got, err := store.HasPrefix(ctx, tc.tenant, tc.prefix); err != nil || got != tc.want {
			t.Errorf("HasPrefix(%q) = %v, %v; want %v", tc.prefix, got, err, tc.want)
		}
	}
}

func TestForgetFile_ScopedToTenantRegistryAndFile(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	regA, regB := uniqueSlug("reg"), uniqueSlug("reg")
	chart := registry.Artifact{Ecosystem: "helm-published", Name: "mychart", Version: "1.0.0", Path: "mychart-1.0.0.tgz"}
	other := registry.Artifact{Ecosystem: "helm-published", Name: "mychart", Version: "2.0.0", Path: "mychart-2.0.0.tgz"}
	keys := map[string]struct {
		tenant string
		art    registry.Artifact
	}{
		regA + "/oci/blobs/gone":        {tenantA, chart},
		regA + "/oci/blobs/other":       {tenantA, other},
		regB + "/oci/blobs/same":        {tenantA, chart},
		regA + "-b/oci/blobs/lookalike": {tenantB, chart},
	}
	for key, f := range keys {
		if err := store.RecordCache(ctx, f.tenant, key, f.art, 1, "a", "", "c"); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.ForgetFile(ctx, tenantA, regA+"/", chart); err != nil {
		t.Fatalf("ForgetFile: %v", err)
	}
	// Forgetting a file with no row is not an error.
	if err := store.ForgetFile(ctx, tenantA, regA+"/", chart); err != nil {
		t.Fatalf("ForgetFile again: %v", err)
	}
	for key, f := range keys {
		_, err := store.GetByKey(ctx, f.tenant, key)
		if gone := err != nil; gone != (key == regA+"/oci/blobs/gone") {
			t.Errorf("%s: forgotten = %v (%v)", key, gone, err)
		}
	}
}

func TestRecordCache_KeepsTheMirrorRegistry(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)

	regID := "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	key := uniqueSlug("reg") + "/npm/left_pad/left_pad-1.0.0.tgz"
	art := registry.Artifact{Ecosystem: "npm", Name: "left_pad", Version: "1.0.0", Path: "left_pad-1.0.0.tgz", RegistryID: regID}
	if err := store.RecordCache(ctx, tenant, key, art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	rec, err := store.GetByKey(ctx, tenant, key)
	if err != nil || rec.RegistryID != regID || rec.MirrorID() != regID {
		t.Fatalf("record = %+v, %v; want registry %s", rec, err, regID)
	}

	// A hosted registry's file, or one cached before the column, names none.
	art.RegistryID = ""
	key2 := uniqueSlug("reg") + "/npm/left_pad/left_pad-1.0.0.tgz"
	if err := store.RecordCache(ctx, tenant, key2, art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if rec, err := store.GetByKey(ctx, tenant, key2); err != nil || rec.MirrorID() != "" {
		t.Fatalf("record = %+v, %v; want no mirror", rec, err)
	}
}

func TestHasPrefix_ScopedToTenantAndPrefix(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	// storage_key is unique across tenants; a registry id is, in practice.
	reg := uniqueSlug("reg")
	key := reg + "/npm/left_pad/left_pad-1.0.0.tgz"
	art := registry.Artifact{Ecosystem: "npm", Name: "left_pad", Version: "1.0.0", Path: "left_pad-1.0.0.tgz"}
	if err := store.RecordCache(ctx, tenantA, key, art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		tenant, prefix string
		want           bool
	}{
		{tenantA, reg + "/npm/left_pad/", true},
		{tenantA, reg + "/npm/", true},
		// An underscore in a name is a literal, not a wildcard.
		{tenantA, reg + "/npm/left-pad/", false},
		{tenantA, reg + "/npm/left%/", false},
		{tenantA, reg + "-other/npm/left_pad/", false},
		// Another tenant's rows are not visible.
		{tenantB, reg + "/npm/left_pad/", false},
	} {
		got, err := store.HasPrefix(ctx, tc.tenant, tc.prefix)
		if err != nil || got != tc.want {
			t.Errorf("HasPrefix(%q, %q) = %v, %v; want %v", tc.tenant[:8], tc.prefix, got, err, tc.want)
		}
	}
}
