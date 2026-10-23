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
// the registry being reserved on, and matches globs against the lowercase
// namespace of a module or a provider that still has a version.
func TestStores_FindHostedName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	organization, err := orgpg.New(f.db).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(f.db, rbacpg.New(f.db))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	t1, err := tenants.CreateTenant(ctx, organization.ID, "One", "tf-fh-one-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := tenants.CreateTenant(ctx, organization.ID, "Two", "tf-fh-two-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	regs := registriespg.New(f.db, "tf.test")
	hostedReg := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	reg1, reg2 := hostedReg(t1.ID, "tfh1-"+suffix), hostedReg(t2.ID, "tfh2-"+suffix)
	// f.tenant and f.a belong to another organisation.
	foreign, regForeign := f.tenant, f.a

	module := func(tenantID, registryID, namespace, name string) {
		t.Helper()
		if _, _, err := f.store.PublishVersion(ctx, tenantID, registryID, namespace, name, sys, testVersion("1.0.0"), ok); err != nil {
			t.Fatalf("publish module %s/%s: %v", namespace, name, err)
		}
	}
	provider := func(tenantID, registryID, namespace, typ string) {
		t.Helper()
		if _, _, err := f.providers.PublishProviderVersion(ctx, tenantID, registryID, namespace, typ, testProviderVersion("1.0.0"), ok); err != nil {
			t.Fatalf("publish provider %s/%s: %v", namespace, typ, err)
		}
	}
	module(t1.ID, reg1, "acme", "vpc")
	provider(t2.ID, reg2, "snake_case", "random")
	module(foreign, regForeign, "foreign", "only")

	scope := reservations.ScopeOrganization
	findModule := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, found, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("modules FindHostedName(%v): %v", globs, err)
		}
		return got, found
	}
	findProvider := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, found, err := f.providers.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("providers FindHostedName(%v): %v", globs, err)
		}
		return got, found
	}

	// A namespace finds a module in another registry of the organisation (also
	// another tenant's) but not in the registry reserved on.
	if got, found := findModule(t2.ID, reg2, "acme"); !found || got.Name != "acme/vpc/aws" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("module across tenants of the organisation: %+v, %v", got, found)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, found := findModule(t2.ID, "", "acme"); found {
		t.Fatal("a tenant-scoped search found a sibling tenant's module")
	}
	if got, found := findModule(t1.ID, "", "acme"); !found || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own module: %+v, %v", got, found)
	}
	if _, found := findProvider(t1.ID, "", "snake_case"); found {
		t.Fatal("a tenant-scoped search found a sibling tenant's provider")
	}
	if got, found := findProvider(t2.ID, "", "snake_case"); !found || got.TenantID != t2.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own provider: %+v, %v", got, found)
	}
	scope = reservations.ScopeOrganization
	if _, found := findModule(t1.ID, reg1, "acme"); found {
		t.Fatal("the registry's own module must not conflict with itself")
	}
	if _, found := findModule(t1.ID, "", "acme"); !found {
		t.Fatal("no exclusion: the module must be found")
	}
	// Namespaces are matched whole, with the case folded.
	if _, found := findModule(t2.ID, reg2, "acm"); found {
		t.Fatal("a partial namespace must not match")
	}
	if got, found := findModule(t2.ID, reg2, "ac*"); !found || got.Name != "acme/vpc/aws" {
		t.Fatalf("a wildcard glob: %+v, %v", got, found)
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, found := findProvider(t1.ID, reg1, "snake_cas_"); found {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, found := findProvider(t1.ID, reg1, "snake_case"); !found || got.Name != "snake_case/random" || got.RegistryID != reg2 {
		t.Fatalf("the provider's namespace must match: %+v, %v", got, found)
	}
	if _, found := findProvider(t1.ID, reg1, "acme"); found {
		t.Fatal("a module's namespace was found among providers")
	}
	if _, found := findModule(t1.ID, reg1, "snake_case"); found {
		t.Fatal("a provider's namespace was found among modules")
	}
	if _, found := findModule(t1.ID, ""); found {
		t.Fatal("no globs must find nothing")
	}

	// Content with nothing but purged versions no longer holds its namespace.
	if _, _, err := f.store.RemoveVersion(ctx, t1.ID, reg1, "acme", "vpc", sys, "1.0.0", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, found := findModule(t2.ID, reg2, "acme"); !found {
		t.Fatal("a removed but retained module still holds its namespace")
	}
	if _, _, err := f.store.PurgeVersion(ctx, t1.ID, reg1, "acme", "vpc", sys, "1.0.0", "u", func(context.Context, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, found := findModule(t2.ID, reg2, "acme"); found {
		t.Fatal("a fully purged module must not hold its namespace")
	}
	if _, _, err := f.providers.RemoveProviderVersion(ctx, t2.ID, reg2, "snake_case", "random", "1.0.0", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.providers.PurgeProviderVersion(ctx, t2.ID, reg2, "snake_case", "random", "1.0.0", "u", func(context.Context, []string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, found := findProvider(t1.ID, reg1, "snake_case"); found {
		t.Fatal("a fully purged provider must not hold its namespace")
	}

	// Another organisation's content is invisible, both ways.
	if _, found := findModule(t1.ID, reg1, "foreign"); found {
		t.Fatal("a module of another organisation was found")
	}
	module(t1.ID, reg1, "mine", "net")
	if _, found := findModule(foreign, regForeign, "mine"); found {
		t.Fatal("the other organisation sees this organisation's module")
	}
}
