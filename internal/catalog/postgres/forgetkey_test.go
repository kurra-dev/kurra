package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestForgetKey_ScopedToTenantAndExactKey(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	key := uniqueSlug("reg") + "/npm/left_pad/a.tgz"
	record := func(tenant, key, path string) {
		t.Helper()
		art := registry.Artifact{Ecosystem: "npm", Name: "left_pad", Version: "1.0.0", Path: path}
		if err := store.RecordCache(ctx, tenant, key, art, 1, "a", "b", "c"); err != nil {
			t.Fatal(err)
		}
	}
	record(tenantA, key, "a.tgz")
	// Another object whose key only begins with the forgotten one.
	record(tenantA, key+".sig", "a.tgz.sig")
	record(tenantB, key+"-theirs", "a.tgz")

	has := func(tenant, key string) bool {
		t.Helper()
		_, err := store.GetByKey(ctx, tenant, key)
		if err != nil && !errors.Is(err, catalog.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}

	// Another tenant cannot forget it.
	if err := store.ForgetKey(ctx, tenantB, key); err != nil {
		t.Fatal(err)
	}
	if !has(tenantA, key) {
		t.Fatal("another tenant's forget dropped the row")
	}

	if err := store.ForgetKey(ctx, tenantA, key); err != nil {
		t.Fatal(err)
	}
	if err := store.ForgetKey(ctx, tenantA, key); err != nil {
		t.Fatalf("forgetting a key with no row = %v, want nil", err)
	}
	for _, tc := range []struct {
		tenant, key string
		want        bool
	}{
		{tenantA, key, false},
		{tenantA, key + ".sig", true},
		{tenantB, key + "-theirs", true},
	} {
		if got := has(tc.tenant, tc.key); got != tc.want {
			t.Errorf("row of %q present = %v; want %v", tc.key, got, tc.want)
		}
	}
}
