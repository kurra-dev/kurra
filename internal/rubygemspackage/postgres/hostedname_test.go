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
// the registry being reserved on, and matches globs literally against the
// gem's name key.
func TestStore_FindHostedName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	organization, err := orgpg.New(f.db).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(f.db, rbacpg.New(f.db))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	t1, err := tenants.CreateTenant(ctx, organization.ID, "One", "rg-fh-one-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := tenants.CreateTenant(ctx, organization.ID, "Two", "rg-fh-two-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	regs := registriespg.New(f.db, "")
	hosted := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.RubyGems, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	reg1, reg2 := hosted(t1.ID, "one"), hosted(t2.ID, "two")
	foreign := f.tenant // another organisation
	regForeign := f.a

	publish := func(tenantID, registryID, name string) {
		t.Helper()
		if _, _, err := f.store.PublishVersion(ctx, tenantID, registryID, name, testVersion("1.0.0", "ruby"), ok); err != nil {
			t.Fatalf("publish %s: %v", name, err)
		}
	}
	publish(t1.ID, reg1, "acme-widget")
	publish(t2.ID, reg2, "Snake_Case")
	publish(foreign, regForeign, "foreign-only")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A glob finds a gem in another registry of the organisation (also
	// another tenant's) but not in the registry it is reserved on.
	if got, ok := find(t2.ID, reg2, "acme-*"); !ok || got.Name != "acme-widget" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("glob across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "acme-*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's gem")
	}
	if got, ok := find(t1.ID, "", "acme-*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own gem: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1.ID, reg1, "acme-*"); ok {
		t.Fatal("the registry's own gem must not conflict with itself")
	}
	if _, ok := find(t1.ID, "", "acme-*"); !ok {
		t.Fatal("no exclusion: the gem must be found")
	}
	if _, ok := find(t2.ID, reg2, "acme-gadget"); ok {
		t.Fatal("a different name must not match")
	}
	// LIKE wildcards in the pattern are literal characters, and the match
	// is against the lowercase name key.
	if _, ok := find(t1.ID, reg1, "snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1.ID, reg1, "snake_case"); !ok || got.Name != "snake_case" {
		t.Fatalf("the name key must match: %+v, %v", got, ok)
	}

	// A gem whose versions are all purged no longer holds its name.
	if _, _, err := f.store.RemovePackage(ctx, t1.ID, reg1, "acme-widget", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme-widget"); !ok {
		t.Fatal("a removed but retained gem still holds its name")
	}
	if _, _, err := f.store.PurgePackage(ctx, t1.ID, reg1, "acme-widget", "u", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme-widget"); ok {
		t.Fatal("a fully purged gem must not hold its name")
	}

	// Another organisation's gems are invisible.
	if _, ok := find(t1.ID, reg1, "foreign-only"); ok {
		t.Fatal("a gem of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "snake_case"); ok {
		t.Fatal("the other organisation sees this organisation's gem")
	}
}
