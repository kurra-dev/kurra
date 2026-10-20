package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/reservations"
)

// FindHostedName looks across the organisation's hosted registries, never at
// the registry being reserved on, and matches globs literally against the
// package's vendor.
func TestStore_FindHostedName(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	organization, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	newTenant := func(prefix string) string {
		tenant, err := e.ten.CreateTenant(ctx, organization.ID, prefix, uniq(prefix))
		if err != nil {
			t.Fatalf("CreateTenant: %v", err)
		}
		return tenant.ID
	}
	t1, t2 := newTenant("cmp-fh-one"), newTenant("cmp-fh-two")
	reg1, reg2 := e.hostedRegistry(t, t1), e.hostedRegistry(t, t2)
	foreign := e.tenant(t) // another organisation
	regForeign := e.hostedRegistry(t, foreign)

	vendor1, vendor2 := uniq("acme"), uniq("snake_case")
	e.publish(t, t1, reg1, vendor1+"/widget", "1.0.0")
	e.publish(t, t2, reg2, vendor2+"/thing", "1.0.0")
	e.publish(t, foreign, regForeign, "foreign-only/thing", "1.0.0")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := e.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A vendor finds a package in another registry of the organisation (also
	// another tenant's) but not in the registry it is reserved on.
	if got, ok := find(t2, reg2, vendor1); !ok || got.Name != vendor1+"/widget" || got.RegistryID != reg1 || got.TenantID != t1 {
		t.Fatalf("vendor across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2, "", vendor1); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's package")
	}
	if got, ok := find(t1, "", vendor1); !ok || got.Name != vendor1+"/widget" {
		t.Fatalf("a tenant-scoped search missed the tenant's own package: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1, reg1, vendor1); ok {
		t.Fatal("the registry's own package must not conflict with itself")
	}
	if _, ok := find(t1, "", vendor1); !ok {
		t.Fatal("no exclusion: the package must be found")
	}
	if _, ok := find(t2, reg2, vendor1+"-other"); ok {
		t.Fatal("a different vendor must not match")
	}
	// The match is against the vendor, never the package name, and LIKE
	// wildcards in the pattern are literal characters.
	if _, ok := find(t2, reg2, "widget"); ok {
		t.Fatal("a glob must not match the package half of the name")
	}
	if _, ok := find(t1, reg1, "snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1, reg1, vendor2); !ok || got.Name != vendor2+"/thing" {
		t.Fatalf("the vendor must match: %+v, %v", got, ok)
	}
	if _, ok := find(t1, reg1); ok {
		t.Fatal("no globs find nothing")
	}

	// A package whose versions are all purged no longer holds its vendor.
	if _, _, err := e.store.RemovePackage(ctx, t1, reg1, vendor1, "widget", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2, reg2, vendor1); !ok {
		t.Fatal("a removed but retained package still holds its vendor")
	}
	if _, _, err := e.store.PurgePackage(ctx, t1, reg1, vendor1, "widget", "u", func(context.Context, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2, reg2, vendor1); ok {
		t.Fatal("a fully purged package must not hold its vendor")
	}

	// Another organisation's packages are invisible.
	if _, ok := find(t1, reg1, "foreign-only"); ok {
		t.Fatal("a package of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, vendor2); ok {
		t.Fatal("the other organisation sees this organisation's package")
	}
}
