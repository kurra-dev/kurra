package postgres_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// FindHostedName looks across the organisation's hosted registries, never at
// the registry being reserved on, matches globs literally against the package
// name (case-sensitively), and ignores a name whose packages are all purged.
func TestStore_FindHostedName(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	// A tenant of another organisation, with its own registry.
	organization, err := orgpg.New(f.database).CreateOrganization(ctx, "Foreign")
	if err != nil {
		t.Fatal(err)
	}
	foreignTenant, err := tenancypg.New(f.database, rbacpg.New(f.database)).
		CreateTenant(ctx, organization.ID, "Foreign", "rpm-foreign-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatal(err)
	}
	off := false
	foreignReg, err := registriespg.New(f.database, "").Create(ctx, registries.Registry{
		TenantID: foreignTenant.ID, Ecosystem: ecosystem.RPM, Kind: registries.KindHosted, Slug: "one", DisplayName: "one", StrictMode: &off,
	})
	if err != nil {
		t.Fatal(err)
	}

	f.publish(t, f.registry, testPackage(t, "acme-widget", 0))
	f.publish(t, f.other, testPackage(t, "snake_case", 0))
	if _, err := f.store.PublishPackage(ctx, foreignTenant.ID, foreignReg.ID, testPackage(t, "foreign-only", 0), noStore); err != nil {
		t.Fatal(err)
	}

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A glob finds a package in another registry of the organisation (also
	// another tenant's) but not in the registry it is reserved on.
	if got, ok := find(f.otherTenant, f.other, "acme-*"); !ok || got.Name != "acme-widget" || got.RegistryID != f.registry || got.TenantID != f.tenant {
		t.Fatalf("glob across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(f.otherTenant, "", "acme-*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's package")
	}
	if got, ok := find(f.tenant, "", "acme-*"); !ok || got.TenantID != f.tenant {
		t.Fatalf("a tenant-scoped search missed the tenant's own package: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(f.tenant, f.registry, "acme-*"); ok {
		t.Fatal("the registry's own package must not conflict with itself")
	}
	if _, ok := find(f.tenant, "", "acme-*"); !ok {
		t.Fatal("no exclusion: the package must be found")
	}
	if _, ok := find(f.tenant, f.second, "acme-widget"); !ok {
		t.Fatal("exact name not found")
	}
	if _, ok := find(f.tenant, f.second, "acme-gadget"); ok {
		t.Fatal("a different name must not match")
	}
	if _, ok := find(f.tenant, f.second, "Acme-*"); ok {
		t.Fatal("rpm names are case-sensitive")
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, ok := find(f.tenant, f.registry, "snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if _, ok := find(f.tenant, f.registry, "snake_case"); !ok {
		t.Fatal("the literal name must match")
	}

	// A name whose packages are all purged no longer holds it.
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("acme-widget", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(f.tenant, f.second, "acme-widget"); !ok {
		t.Fatal("a removed but retained package still holds its name")
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("acme-widget", 0), "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(f.tenant, f.second, "acme-widget"); ok {
		t.Fatal("a fully purged package must not hold its name")
	}

	// Another organisation's packages are invisible.
	if _, ok := find(f.tenant, f.registry, "foreign-only"); ok {
		t.Fatal("a package of another organisation was found")
	}
	if _, ok := find(foreignTenant.ID, foreignReg.ID, "snake_case"); ok {
		t.Fatal("the other organisation sees this organisation's package")
	}
}
