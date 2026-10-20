package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/reservations"
)

// FindHostedName looks across the organisation's hosted registries, never at
// the registry being reserved on, and matches globs literally against the
// crate's name key.
func TestStore_FindHostedName(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	organization, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	t1, err := e.ten.CreateTenant(ctx, organization.ID, "One", uniq("fh-one"))
	if err != nil {
		t.Fatal(err)
	}
	t2, err := e.ten.CreateTenant(ctx, organization.ID, "Two", uniq("fh-two"))
	if err != nil {
		t.Fatal(err)
	}
	foreign := e.tenant(t) // another organisation
	reg1 := e.hostedRegistry(t, t1.ID)
	reg2 := e.hostedRegistry(t, t2.ID)
	regForeign := e.hostedRegistry(t, foreign)

	e.publish(t, t1.ID, reg1, "acme-widget", "1.0.0")
	e.publish(t, t2.ID, reg2, "Snake_Case", "1.0.0")
	e.publish(t, foreign, regForeign, "foreign-only", "1.0.0")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := e.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A glob finds a crate in another registry of the organisation (also
	// another tenant's) but not in the registry it is reserved on.
	if got, ok := find(t2.ID, reg2, "acme-*"); !ok || got.Name != "acme-widget" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("glob across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "acme-*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's crate")
	}
	if got, ok := find(t1.ID, "", "acme-*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own crate: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1.ID, reg1, "acme-*"); ok {
		t.Fatal("the registry's own crate must not conflict with itself")
	}
	if _, ok := find(t1.ID, "", "acme-*"); !ok {
		t.Fatal("no exclusion: the crate must be found")
	}
	if _, ok := find(t2.ID, reg2, "acme-widget"); !ok {
		t.Fatal("exact name not found")
	}
	if _, ok := find(t2.ID, reg2, "acme-gadget"); ok {
		t.Fatal("a different name must not match")
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, ok := find(t1.ID, reg1, "snake-cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1.ID, reg1, "snake-case"); !ok || got.Name != "snake-case" {
		t.Fatalf("the name key must match: %+v, %v", got, ok)
	}

	// A crate whose versions are all purged no longer holds its name.
	if _, _, err := e.store.RemovePackage(ctx, t1.ID, reg1, "acme-widget", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme-widget"); !ok {
		t.Fatal("a removed but retained crate still holds its name")
	}
	if _, _, err := e.store.PurgePackage(ctx, t1.ID, reg1, "acme-widget", "u", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme-widget"); ok {
		t.Fatal("a fully purged crate must not hold its name")
	}

	// Another organisation's crates are invisible.
	if _, ok := find(t1.ID, reg1, "foreign-only"); ok {
		t.Fatal("a crate of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "snake-case"); ok {
		t.Fatal("the other organisation sees this organisation's crate")
	}
}
