package postgres_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/reservations"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// FindHostedName looks across the organisation's hosted registries, never at
// the registry being reserved on, and matches globs literally against the
// lowercase groupId of an artifact that still has a version.
func TestStore_FindHostedName(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	organization, err := orgpg.New(f.db).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(f.db, rbacpg.New(f.db))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	t1, err := tenants.CreateTenant(ctx, organization.ID, "One", "mv-fh-one-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := tenants.CreateTenant(ctx, organization.ID, "Two", "mv-fh-two-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	regs := registriespg.New(f.db, "")
	hostedReg := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Maven, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	reg1, reg2 := hostedReg(t1.ID, "one"), hostedReg(t2.ID, "two")
	foreign := f.tenant // another organisation
	regForeign := f.a

	deploy := func(tenantID, registryID, groupID, artifactID string) {
		t.Helper()
		req := claimReq("1.0.0", artifactID+"-1.0.0.jar", "d"+groupID+artifactID, p1)
		req.GroupID, req.ArtifactID = groupID, artifactID
		claim, err := f.store.ClaimFile(ctx, tenantID, registryID, req)
		if err != nil {
			t.Fatalf("claim %s:%s: %v", groupID, artifactID, err)
		}
		if _, err := f.store.CompleteFile(ctx, claim, nil); err != nil {
			t.Fatalf("complete %s:%s: %v", groupID, artifactID, err)
		}
	}
	deploy(t1.ID, reg1, "com.Acme.Widgets", "core")
	deploy(t2.ID, reg2, "org.snake_case", "lib")
	deploy(foreign, regForeign, "net.foreign", "only")

	scope := reservations.ScopeOrganization
	find := func(tenant, exclude string, globs ...string) (reservations.HostedName, bool) {
		t.Helper()
		got, ok, err := f.store.FindHostedName(ctx, scope, tenant, globs, exclude)
		if err != nil {
			t.Fatalf("FindHostedName(%v): %v", globs, err)
		}
		return got, ok
	}

	// A prefix's globs find an artifact in another registry of the
	// organisation (also another tenant's) but not in the registry reserved on.
	if got, ok := find(t2.ID, reg2, "com.acme.widgets", "com.acme.widgets.*"); !ok || got.Name != "com.Acme.Widgets:core" || got.RegistryID != reg1 || got.TenantID != t1.ID {
		t.Fatalf("prefix across tenants of the organisation: %+v, %v", got, ok)
	}
	// A tenant-scoped search reaches the caller's own tenant only.
	scope = reservations.ScopeTenant
	if _, ok := find(t2.ID, "", "com.acme.widgets", "com.acme.widgets.*"); ok {
		t.Fatal("a tenant-scoped search found a sibling tenant's artifact")
	}
	if got, ok := find(t1.ID, "", "com.acme.widgets", "com.acme.widgets.*"); !ok || got.TenantID != t1.ID {
		t.Fatalf("a tenant-scoped search missed the tenant's own artifact: %+v, %v", got, ok)
	}
	scope = reservations.ScopeOrganization
	if _, ok := find(t1.ID, reg1, "com.acme.widgets", "com.acme.widgets.*"); ok {
		t.Fatal("the registry's own package must not conflict with itself")
	}
	if _, ok := find(t1.ID, "", "com.acme.widgets.*"); ok {
		t.Fatal("the group itself is not covered by its own sub-group glob")
	}
	if _, ok := find(t1.ID, "", "com.acme.widgets"); !ok {
		t.Fatal("no exclusion: the package must be found")
	}
	// The prefix is made of whole segments, so a longer first segment does
	// not match.
	if _, ok := find(t2.ID, reg2, "com", "com.*"); !ok {
		t.Fatal("com covers com.acme.widgets")
	}
	if _, ok := find(t2.ID, reg2, "com.acme.wid", "com.acme.wid.*"); ok {
		t.Fatal("a partial segment must not match")
	}
	// LIKE wildcards in the pattern are literal characters.
	if _, ok := find(t1.ID, reg1, "org.snake_cas_"); ok {
		t.Fatal("an underscore in a glob must not act as a wildcard")
	}
	if got, ok := find(t1.ID, reg1, "org.snake_case"); !ok || got.Name != "org.snake_case:lib" {
		t.Fatalf("the group must match: %+v, %v", got, ok)
	}

	// An artifact whose versions are all purged no longer holds its group.
	if _, err := f.store.CommitVersions(ctx, t1.ID, reg1, "com.Acme.Widgets", "core", mavenpackage.CommitRequest{Principal: p1, Versions: []string{"1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RemoveVersion(ctx, t1.ID, reg1, "com.Acme.Widgets", "core", "1.0.0", "u", "r", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "com.acme.widgets"); !ok {
		t.Fatal("a removed but retained artifact still holds its group")
	}
	if _, err := f.store.PurgeVersion(ctx, t1.ID, reg1, "com.Acme.Widgets", "core", "1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(t2.ID, reg2, "com.acme.widgets"); ok {
		t.Fatal("a fully purged artifact must not hold its group")
	}

	// Another organisation's packages are invisible.
	if _, ok := find(t1.ID, reg1, "net.foreign"); ok {
		t.Fatal("a package of another organisation was found")
	}
	if _, ok := find(foreign, regForeign, "org.snake_case"); ok {
		t.Fatal("the other organisation sees this organisation's package")
	}
}
