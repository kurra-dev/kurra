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
// case-folded module path.
func TestStore_FindHostedName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	organization, err := orgpg.New(f.db).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(f.db, rbacpg.New(f.db))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	t1, err := tenants.CreateTenant(ctx, organization.ID, "One", "go-fh-one-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := tenants.CreateTenant(ctx, organization.ID, "Two", "go-fh-two-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	regs := registriespg.New(f.db, "")
	hosted := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Go, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	reg1, reg2 := hosted(t1.ID, "one"), hosted(t2.ID, "two")
	foreign := f.tenant // another organisation
	regForeign := f.a

	publish := func(tenantID, registryID, escapedModule string) {
		t.Helper()
		if _, _, err := f.store.PublishVersion(ctx, tenantID, registryID, escapedModule, testVersion("v1.0.0"), ok); err != nil {
			t.Fatalf("publish %s: %v", escapedModule, err)
		}
	}
	publish(t1.ID, reg1, "example.com/acme/widget")
	publish(t2.ID, reg2, "example.com/!snake_!case")
	publish(foreign, regForeign, "example.com/foreign/only")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A glob finds a module in another registry of the organisation (also
	// another tenant's) but not in the registry it is reserved on.
	if got, ok := find(t2.ID, reg2, "example.com/acme/*"); !ok || got.Name != "example.com/acme/widget" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("glob across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "example.com/acme/*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's module")
	}
	if got, ok := find(t1.ID, "", "example.com/acme/*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own module: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if got, ok := find(t2.ID, reg2, "example.com/acme"); ok {
		t.Fatalf("a prefix glob without its wildcard matched a longer path: %+v", got)
	}
	if _, ok := find(t1.ID, reg1, "example.com/acme/*"); ok {
		t.Fatal("the registry's own module must not conflict with itself")
	}
	if _, ok := find(t1.ID, "", "example.com/acme/*"); !ok {
		t.Fatal("no exclusion: the module must be found")
	}
	if _, ok := find(t2.ID, reg2, "example.com/acme/gadget"); ok {
		t.Fatal("a different path must not match")
	}
	// LIKE wildcards in the pattern are literal characters, and the match is
	// against the case-folded path.
	if _, ok := find(t1.ID, reg1, "example.com/snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1.ID, reg1, "example.com/snake_case"); !ok || got.Name != "example.com/snake_case" {
		t.Fatalf("the case-folded path must match: %+v, %v", got, ok)
	}

	// A module whose versions are all purged no longer holds its path.
	if _, _, err := f.store.RemovePackage(ctx, t1.ID, reg1, "example.com/acme/widget", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "example.com/acme/widget"); !ok {
		t.Fatal("a removed but retained module still holds its path")
	}
	if _, _, err := f.store.PurgePackage(ctx, t1.ID, reg1, "example.com/acme/widget", "u", func(context.Context, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "example.com/acme/widget"); ok {
		t.Fatal("a fully purged module must not hold its path")
	}

	// Another organisation's modules are invisible.
	if _, ok := find(t1.ID, reg1, "example.com/foreign/*"); ok {
		t.Fatal("a module of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "example.com/snake_case"); ok {
		t.Fatal("the other organisation sees this organisation's module")
	}
}
