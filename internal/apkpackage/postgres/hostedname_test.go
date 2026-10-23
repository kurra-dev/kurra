package postgres_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/apkpackage"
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
// package name, case-sensitively.
func TestStore_FindHostedName(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	// A tenant of another organisation, with its own registry.
	organization, err := orgpg.New(f.database).CreateOrganization(ctx, "Foreign")
	if err != nil {
		t.Fatal(err)
	}
	foreignTenant, err := tenancypg.New(f.database, rbacpg.New(f.database)).
		CreateTenant(ctx, organization.ID, "Foreign", "apk-foreign-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatal(err)
	}
	off := false
	foreignReg, err := registriespg.New(f.database, "").Create(ctx, registries.Registry{
		TenantID: foreignTenant.ID, Ecosystem: ecosystem.Apk, Kind: registries.KindHosted, Slug: "one", DisplayName: "one", StrictMode: &off,
	})
	if err != nil {
		t.Fatal(err)
	}

	publish(t, f, f.registry, pkg(t, "acme-widget", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.PublishPackage(ctx, f.otherTenant, f.other, []apkpackage.RepoRef{edgeMain}, pkg(t, "snake.case", "1.0-r0", "x86_64")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PublishPackage(ctx, foreignTenant.ID, foreignReg.ID, []apkpackage.RepoRef{edgeMain}, pkg(t, "foreign-only", "1.0-r0", "x86_64")); err != nil {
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
	if got, ok := find(f.tenant, f.second, "acme-*"); !ok || got.RegistryID != f.registry || got.Name != "acme-widget" {
		t.Errorf("acme-* = %+v %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(f.otherTenant, "", "acme-*"); ok {
		t.Error("a tenant-scoped search found a sibling tenant's package")
	}
	if got, ok := find(f.tenant, "", "acme-*"); !ok || got.TenantID != f.tenant {
		t.Errorf("a tenant-scoped search missed the tenant's own package: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(f.tenant, f.registry, "acme-*"); ok {
		t.Error("the registry's own package held its name against itself")
	}
	if got, ok := find(f.tenant, f.second, "snake.case"); !ok || got.TenantID != f.otherTenant {
		t.Errorf("another tenant of the organisation = %+v %v", got, ok)
	}
	if _, ok := find(f.tenant, f.second, "snake?case"); ok {
		t.Error("a glob matched with a SQL wildcard")
	}
	if _, ok := find(f.tenant, f.second, "foreign-*"); ok {
		t.Error("another organisation's package held a name")
	}
	if _, ok := find(f.tenant, f.second, "ACME-*"); ok {
		t.Error("matching is case-sensitive")
	}
	if _, ok := find(f.tenant, ""); ok {
		t.Error("no globs found a name")
	}
}

// A purged package no longer holds its name; a removed one does.
func TestStore_FindHostedName_PurgedPackagesNoLongerHoldTheName(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "widget", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("widget", "1.0-r0"), "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.store.FindHostedName(ctx, reservations.ScopeTenant, f.tenant, []string{"widget"}, f.second); !ok {
		t.Error("a removed package should still hold its name")
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("widget", "1.0-r0"), "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.store.FindHostedName(ctx, reservations.ScopeTenant, f.tenant, []string{"widget"}, f.second); ok {
		t.Error("a purged package should release its name")
	}
}

func TestStore_AllVersionsPurged(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if ok, err := f.store.AllVersionsPurged(ctx, f.tenant, "widget"); err != nil || !ok {
		t.Fatalf("no packages = %v, %v, want true", ok, err)
	}
	publish(t, f, f.registry, pkg(t, "widget", "1.0-r0", "x86_64"), edgeMain)
	publish(t, f, f.registry, pkg(t, "widget", "2.0-r0", "x86_64"), edgeMain)
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, "widget"); ok {
		t.Error("published versions are not purged")
	}
	for _, v := range []string{"1.0-r0", "2.0-r0"} {
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("widget", v), "a", ""); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, "widget"); ok {
		t.Error("removed versions can be restored, so they are not purged")
	}
	for _, v := range []string{"1.0-r0", "2.0-r0"} {
		if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("widget", v), "a", nil); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, "widget"); !ok {
		t.Error("every version is purged")
	}
	if ok, _ := f.store.AllVersionsPurged(ctx, f.otherTenant, "widget"); !ok {
		t.Error("another tenant has none")
	}
}
