package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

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
