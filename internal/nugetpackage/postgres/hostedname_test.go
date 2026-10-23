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
// package's lowercase id key.
func TestStore_FindHostedName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	organization, err := orgpg.New(f.db).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(f.db, rbacpg.New(f.db))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	t1, err := tenants.CreateTenant(ctx, organization.ID, "One", "ng-fh-one-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := tenants.CreateTenant(ctx, organization.ID, "Two", "ng-fh-two-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	regs := registriespg.New(f.db, "")
	hosted := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.NuGet, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	reg1, reg2 := hosted(t1.ID, "one"), hosted(t2.ID, "two")
	foreign := f.tenant // another organisation
	regForeign := f.a

	publish := func(tenantID, registryID, id string) {
		t.Helper()
		if _, _, err := f.store.PublishVersion(ctx, tenantID, registryID, id, testVersion(t, "1.0.0"), ok); err != nil {
			t.Fatalf("publish %s: %v", id, err)
		}
	}
	publish(t1.ID, reg1, "Acme.Widgets.Core")
	publish(t2.ID, reg2, "Snake_Case")
	publish(foreign, regForeign, "Foreign.Only")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A prefix's globs find an id in another registry of the organisation
	// (also another tenant's) but not in the registry reserved on.
	if got, ok := find(t2.ID, reg2, "acme.widgets", "acme.widgets.*"); !ok || got.Name != "acme.widgets.core" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("prefix across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "acme.widgets", "acme.widgets.*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's package")
	}
	if got, ok := find(t1.ID, "", "acme.widgets", "acme.widgets.*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own package: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1.ID, reg1, "acme.widgets", "acme.widgets.*"); ok {
		t.Fatal("the registry's own package must not conflict with itself")
	}
	if _, ok := find(t1.ID, "", "acme.widgets.*"); !ok {
		t.Fatal("no exclusion: the package must be found")
	}
	// The prefix is made of whole segments, so a longer first segment does
	// not match.
	if _, ok := find(t2.ID, reg2, "acme", "acme.*"); !ok {
		t.Fatal("acme covers acme.widgets.core")
	}
	if _, ok := find(t2.ID, reg2, "acme.wid", "acme.wid.*"); ok {
		t.Fatal("a partial segment must not match")
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, ok := find(t1.ID, reg1, "snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1.ID, reg1, "snake_case"); !ok || got.Name != "snake_case" {
		t.Fatalf("the id key must match: %+v, %v", got, ok)
	}

	// A package whose versions are all purged no longer holds its id.
	if _, _, err := f.store.RemovePackage(ctx, t1.ID, reg1, "Acme.Widgets.Core", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme.widgets.core"); !ok {
		t.Fatal("a removed but retained package still holds its id")
	}
	if _, _, err := f.store.PurgePackage(ctx, t1.ID, reg1, "Acme.Widgets.Core", "u", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "acme.widgets.core"); ok {
		t.Fatal("a fully purged package must not hold its id")
	}

	// Another organisation's packages are invisible.
	if _, ok := find(t1.ID, reg1, "foreign.only"); ok {
		t.Fatal("a package of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "snake_case"); ok {
		t.Fatal("the other organisation sees this organisation's package")
	}
}
