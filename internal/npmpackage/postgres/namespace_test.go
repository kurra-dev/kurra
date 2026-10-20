package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// Every version of a name must be purged, in every hosted registry of the
// tenant, before the name counts as purged.
func TestStore_AllVersionsPurged(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	other := e.tenant(t)
	regA := e.hostedRegistry(t, tenantID)
	regB := e.hostedRegistry(t, tenantID)

	check := func(tenant, name string, want bool) {
		t.Helper()
		got, err := e.store.AllVersionsPurged(ctx, tenant, name)
		if err != nil || got != want {
			t.Fatalf("AllVersionsPurged(%q) = %v, %v; want %v", name, got, err, want)
		}
	}

	// No rows at all (a name that was never here, or a purged registry's
	// rows are gone): nothing is left to serve.
	check(tenantID, "ghost", true)

	publish(t, e, tenantID, regA, "left-pad", "1.0.0", nil)
	publish(t, e, tenantID, regA, "left-pad", "1.1.0", nil)
	publish(t, e, tenantID, regB, "left-pad", "2.0.0", nil)
	check(tenantID, "left-pad", false)
	// Another tenant's rows are not looked at, in either direction.
	check(other, "left-pad", true)

	removal := npmpackage.Removal{By: "u"}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, regA, "left-pad", "1.0.0", removal); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PurgeVersion(ctx, tenantID, regA, "left-pad", "1.0.0", "u"); err != nil {
		t.Fatal(err)
	}
	// 1.1.0 is still ready and 1.0.0 is the only purged one.
	check(tenantID, "left-pad", false)

	if _, _, err := e.store.RemovePackage(ctx, tenantID, regA, "left-pad", removal); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PurgePackage(ctx, tenantID, regA, "left-pad", "u"); err != nil {
		t.Fatal(err)
	}
	// Registry A is fully purged, but registry B still serves 2.0.0.
	check(tenantID, "left-pad", false)

	// A removed but retained version still blocks it.
	if _, _, err := e.store.RemovePackage(ctx, tenantID, regB, "left-pad", removal); err != nil {
		t.Fatal(err)
	}
	check(tenantID, "left-pad", false)
	if _, err := e.store.PurgePackage(ctx, tenantID, regB, "left-pad", "u"); err != nil {
		t.Fatal(err)
	}
	check(tenantID, "left-pad", true)
}

// FindHostedName looks across the organisation's hosted registries, never
// at the registry being reserved on, and matches globs literally.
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

	publish(t, e, t1.ID, reg1, "@acme/widget", "1.0.0", nil)
	publish(t, e, t2.ID, reg2, "snake_case", "1.0.0", nil)
	publish(t, e, foreign, regForeign, "foreign-only", "1.0.0", nil)

	scope := reservations.ScopeOrganization
	find := func(tenant string, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := e.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A scope-style glob finds a package in the tenant's other registry
	// but not in the registry it is reserved on.
	if got, ok := find(t2.ID, reg2, "@acme", "@acme/*"); !ok || got.Name != "@acme/widget" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("scope glob across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "@acme", "@acme/*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's package")
	}
	if got, ok := find(t1.ID, "", "@acme", "@acme/*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own package: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1.ID, reg1, "@acme", "@acme/*"); ok {
		t.Fatal("the registry's own package must not conflict with itself")
	}
	// An empty exclusion looks everywhere.
	if _, ok := find(t1.ID, "", "@acme/*"); !ok {
		t.Fatal("no exclusion: the package must be found")
	}
	// Exact names and star globs.
	if _, ok := find(t2.ID, reg2, "@acme/widget"); !ok {
		t.Fatal("exact name not found")
	}
	if _, ok := find(t2.ID, reg2, "@acme/wid*"); !ok {
		t.Fatal("prefix glob not found")
	}
	if _, ok := find(t2.ID, reg2, "@acme/gadget"); ok {
		t.Fatal("a different name must not match")
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, ok := find(t1.ID, reg1, "snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if _, ok := find(t1.ID, reg1, "snake_case"); !ok {
		t.Fatal("the literal underscore name must match")
	}
	// A package whose versions are all purged no longer holds its name.
	if _, _, err := e.store.RemovePackage(ctx, t1.ID, reg1, "@acme/widget", npmpackage.Removal{By: "u"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "@acme/widget"); !ok {
		t.Fatal("a removed but retained package still holds its name")
	}
	if _, err := e.store.PurgePackage(ctx, t1.ID, reg1, "@acme/widget", "u"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "@acme/widget"); ok {
		t.Fatal("a fully purged package must not hold its name")
	}
	// Another organisation's packages are invisible.
	if _, ok := find(t1.ID, reg1, "foreign-only"); ok {
		t.Fatal("a package of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "@acme/widget"); ok {
		t.Fatal("the other organisation sees this organisation's package")
	}
}
