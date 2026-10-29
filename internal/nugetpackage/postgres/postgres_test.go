package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	nugetpackagepg "github.com/kurra-dev/kurra/internal/nugetpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// fixture is a fresh tenant with two hosted NuGet registries, and the store
// over a migrated database. KURRA_TEST_DATABASE_URL unset self-skips.
type fixture struct {
	store  *nugetpackagepg.Store
	tenant string
	a, b   string // registry ids
	regs   *registriespg.Store
	tombs  *tombstonespg.Store
	db     *bun.DB
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	slug := "nuget-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	create := func(slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.NuGet, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	return fixture{
		store: nugetpackagepg.New(database), tenant: tenant.ID, a: create("a"), b: create("b"),
		regs: regs, tombs: tombstonespg.New(database), db: database,
	}
}

// searchVersions searches registry for q with no filter, on one page, and
// returns the version keys of every hit, each prefixed with its package key.
func (f fixture) searchVersions(t *testing.T, tenant, registry, q string) []string {
	t.Helper()
	page, err := f.store.Search(context.Background(), tenant, registry, nugetpackage.SearchQuery{Q: q, Prerelease: true, SemVer2: true, Take: 1000})
	if err != nil {
		t.Fatalf("Search(%q): %v", q, err)
	}
	var out []string
	for _, h := range page.Hits {
		for _, v := range h.Versions {
			out = append(out, h.Key+" "+v)
		}
	}
	return out
}

func testVersion(t *testing.T, version string) nugetpackage.Version {
	t.Helper()
	key, err := nugetpackage.ParseVersion(version)
	if err != nil {
		t.Fatal(err)
	}
	return nugetpackage.Version{
		Version: version, VersionKey: key, NuspecXML: "<package/>",
		Metadata:      nugetpackage.Metadata{Authors: "a", Description: "d", Tags: "one two", Title: "Title " + version},
		ContentDigest: "d", PackageHash: "h", SizeBytes: 1,
	}
}

func ok(context.Context) error { return nil }

// A failed store releases the claim with nothing committed, so a retry of the
// same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, "1.0.0"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "acme.widgets"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("ListVersions after a failed push: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, "1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme.widgets", testVersion(t, "1.0"), countingStore); !errors.Is(err, nugetpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion (1.0 is 1.0.0): err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// The pending row is the claim: while store runs, a second push of the version
// is refused without calling store, and nothing is listed or downloadable
// until the push finishes.
func TestStore_PublishVersion_PendingClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() {
		defer wg.Done()
		_, _, firstErr = f.store.PublishVersion(ctx, f.tenant, f.a, "Pend", testVersion(t, "1.0.0"), func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "pend", testVersion(t, "1.0"), func(context.Context) error {
		t.Error("store ran for a version whose claim is held")
		return nil
	}); !errors.Is(err, nugetpackage.ErrVersionPending) {
		t.Fatalf("second push: err = %v, want ErrVersionPending (1.0 is 1.0.0)", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "pend"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("a pending version is listed: err = %v", err)
	}
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "pend", "1.0.0"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("a pending version is downloadable: err = %v", err)
	}
	if got := f.searchVersions(t, f.tenant, f.a, ""); len(got) != 0 {
		t.Errorf("a pending version is searchable: %v", got)
	}
	if _, _, err := f.store.SetListed(ctx, f.tenant, f.a, "pend", "1.0.0", false); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("a pending version can be unlisted: err = %v", err)
	}
	// A different version of the package is not held up.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "pend", testVersion(t, "2.0.0"), ok); err != nil {
		t.Errorf("another version was held up by the claim: %v", err)
	}

	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first push: %v", firstErr)
	}
	if _, v, err := f.store.GetVersion(ctx, f.tenant, f.a, "pend", "1.0.0"); err != nil || v.State != nugetpackage.StateReady {
		t.Fatalf("after the push: %+v, %v", v, err)
	}
}

// A claim deleted while the content is written (a purge, a cleanup) makes the
// push fail rather than publish.
func TestStore_PublishVersion_ClaimLost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "lost", testVersion(t, "1.0.0"), func(ctx context.Context) error {
		_, err := f.db.ExecContext(ctx, "DELETE FROM nuget_package_versions WHERE registry_id = ?", f.a)
		return err
	})
	if !errors.Is(err, nugetpackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "lost"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("a lost claim published: err = %v", err)
	}
}

// Packages belong to a registry of a tenant: the same id in two registries is
// two packages, and another tenant's registry id finds nothing.
func TestStore_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Shared", testVersion(t, "1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, "shared", testVersion(t, "2.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	pkgA, va, err := f.store.ListVersions(ctx, f.tenant, f.a, "SHARED")
	if err != nil || len(va) != 1 || va[0].VersionKey != "1.0.0" || pkgA.DisplayID != "Shared" || pkgA.Key != "shared" {
		t.Fatalf("registry a: %+v %+v %v", pkgA, va, err)
	}
	pkgB, vb, err := f.store.ListVersions(ctx, f.tenant, f.b, "shared")
	if err != nil || len(vb) != 1 || vb[0].VersionKey != "2.0.0" || pkgB.DisplayID != "shared" || pkgB.ID == pkgA.ID {
		t.Fatalf("registry b: %+v %+v %v", pkgB, vb, err)
	}
	other := "00000000-0000-0000-0000-0000000000ff"
	if _, _, err := f.store.ListVersions(ctx, other, f.a, "shared"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("another tenant lists the package: %v", err)
	}
	if _, _, err := f.store.GetVersion(ctx, other, f.a, "shared", "1.0.0"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("another tenant gets the version: %v", err)
	}
	if got := f.searchVersions(t, other, f.a, ""); len(got) != 0 {
		t.Errorf("another tenant searches the registry: %v", got)
	}
	if _, _, err := f.store.SetListed(ctx, other, f.a, "shared", "1.0.0", false); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("another tenant unlists: %v", err)
	}
	if n, err := f.store.DeleteRegistryRows(ctx, other, f.a); err != nil || n != 0 {
		t.Errorf("another tenant deletes the registry's rows: %d, %v", n, err)
	}
	// 1.0.0 of registry a is a different version of a different package from
	// 1.0.0 of registry b.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, "shared", testVersion(t, "1.0.0"), ok); err != nil {
		t.Errorf("the same version in another registry was refused: %v", err)
	}
}

// Versions are keyed canonically and ids case-insensitively.
func TestStore_CanonicalVersionsAndIDs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Canon", testVersion(t, "1.0-Beta"), ok); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0-beta", "1.0.0.0-BETA", "01.0.0-beta+meta"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "CANON", testVersion(t, v), ok); !errors.Is(err, nugetpackage.ErrVersionExists) {
			t.Errorf("publish %s: err = %v, want ErrVersionExists", v, err)
		}
	}
	for _, v := range []string{"1.0.0-beta", "1.0-BETA", "1.0.0-Beta+x"} {
		if _, got, err := f.store.GetVersion(ctx, f.tenant, f.a, "canon", v); err != nil || got.Version != "1.0-Beta" || got.VersionKey != "1.0.0-beta" {
			t.Errorf("GetVersion(%s) = %+v, %v", v, got, err)
		}
	}
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "canon", "garbage"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("GetVersion(garbage): %v", err)
	}
}

// A tombstone on any spelling stops every other spelling, and a removed row
// stops a push too.
func TestStore_TombstonesAndRemovedVersions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, ecosystem.NuGet, "Gone", "1.0", tombstones.KindPurged, "test", ""); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "1.0", "1.0.0.0+x"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gone", testVersion(t, v), func(context.Context) error {
			t.Error("store ran for a tombstoned version")
			return nil
		}); !errors.Is(err, nugetpackage.ErrVersionRemoved) {
			t.Errorf("publish %s: err = %v, want ErrVersionRemoved", v, err)
		}
	}
	// The tombstone is per registry: the other one publishes it.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, "gone", testVersion(t, "1.0.0"), ok); err != nil {
		t.Errorf("registry b was refused a version tombstoned in registry a: %v", err)
	}
	// An id left with no ready version is not found, and does not own the name.
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "gone"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("an id with only refused pushes is listed: %v", err)
	}

	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "rem", testVersion(t, "1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{nugetpackage.StateRemoved, nugetpackage.StatePurged} {
		if _, err := f.db.ExecContext(ctx, "UPDATE nuget_package_versions SET state = ? WHERE registry_id = ?", state, f.a); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "rem", testVersion(t, "1.0"), ok); !errors.Is(err, nugetpackage.ErrVersionRemoved) {
			t.Errorf("publish over a %s version: err = %v, want ErrVersionRemoved", state, err)
		}
		if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "rem", "1.0.0"); !errors.Is(err, nugetpackage.ErrNotFound) {
			t.Errorf("a %s version is served: %v", state, err)
		}
		if _, _, err := f.store.SetListed(ctx, f.tenant, f.a, "rem", "1.0.0", true); !errors.Is(err, nugetpackage.ErrNotFound) {
			t.Errorf("a %s version can be relisted: %v", state, err)
		}
	}
}

func TestStore_ListedAndSearch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, p := range []struct{ id, version string }{{"Beta.Pkg", "1.0.0"}, {"Alpha.Pkg", "1.0.0"}, {"Alpha.Pkg", "2.0.0"}} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, p.id, testVersion(t, p.version), ok); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.store.Search(ctx, f.tenant, f.a, nugetpackage.SearchQuery{Take: 20})
	if err != nil || page.Total != 2 || len(page.Hits) != 2 || page.Hits[0].Key != "alpha.pkg" || page.Hits[0].DisplayID != "Alpha.Pkg" ||
		page.Hits[0].Latest.VersionKey != "2.0.0" || page.Hits[1].Key != "beta.pkg" {
		t.Fatalf("Search(\"\") = %+v, %v", page, err)
	}
	if got := f.searchVersions(t, f.tenant, f.a, ""); len(got) != 3 || got[0] != "alpha.pkg 1.0.0" || got[2] != "beta.pkg 1.0.0" {
		t.Fatalf("Search(\"\") versions = %v", got)
	}
	for q, want := range map[string]int{"alpha": 2, "ALPHA pkg": 2, "title": 3, "one": 3, "two  one": 3, "title 2.0.0": 2, "nomatch": 0, "alpha beta": 0, "%": 0, "_": 0, `\`: 0} {
		if got := f.searchVersions(t, f.tenant, f.a, q); len(got) != want {
			t.Errorf("Search(%q) = %d versions; want %d", q, len(got), want)
		}
	}
	if got := f.searchVersions(t, f.tenant, f.b, ""); len(got) != 0 {
		t.Errorf("another registry's search returned %d versions", len(got))
	}

	v, changed, err := f.store.SetListed(ctx, f.tenant, f.a, "ALPHA.pkg", "2", false)
	if err != nil || v.Listed || !changed {
		t.Fatalf("SetListed(false) = %+v, %v", v, err)
	}
	if got := f.searchVersions(t, f.tenant, f.a, "alpha"); len(got) != 1 || got[0] != "alpha.pkg 1.0.0" {
		t.Errorf("an unlisted version is searchable: %+v", got)
	}
	// The unlisted version is still downloadable and listed in ListVersions.
	if _, got, err := f.store.GetVersion(ctx, f.tenant, f.a, "alpha.pkg", "2.0.0"); err != nil || got.Listed {
		t.Errorf("GetVersion of an unlisted version = %+v, %v", got, err)
	}
	if _, all, err := f.store.ListVersions(ctx, f.tenant, f.a, "alpha.pkg"); err != nil || len(all) != 2 {
		t.Errorf("ListVersions = %d versions, %v; want both", len(all), err)
	}
	// Relisting a listed version succeeds and leaves it listed.
	for i := range 2 {
		v, changed, err := f.store.SetListed(ctx, f.tenant, f.a, "alpha.pkg", "2.0.0", true)
		if err != nil || !v.Listed || changed != (i == 0) {
			t.Fatalf("SetListed(true) #%d = %+v, changed %v, %v", i, v, changed, err)
		}
	}
}

// First pushes of different versions of a new package race on the package row;
// all succeed. Pushes of one version: exactly one wins.
func TestStore_ConcurrentPublishes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const n = 10
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, errs[i] = f.store.PublishVersion(ctx, f.tenant, f.a, "Race", testVersion(t, fmt.Sprintf("1.0.%d", i)), ok)
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("publish %d: %v", i, err)
		}
	}
	if _, all, err := f.store.ListVersions(ctx, f.tenant, f.a, "race"); err != nil || len(all) != n {
		t.Fatalf("%d versions, %v; want %d", len(all), err, n)
	}

	wins := 0
	var mu sync.Mutex
	start = make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Same", testVersion(t, "1.0.0"), ok)
			switch {
			case err == nil:
				mu.Lock()
				wins++
				mu.Unlock()
			case errors.Is(err, nugetpackage.ErrVersionExists), errors.Is(err, nugetpackage.ErrVersionPending):
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d pushes of one version won, want 1", wins)
	}
}

// Purging a registry deletes its rows through the hook, only for that
// registry, and a second run changes nothing.
func TestPurgeHook_DeletesRegistryRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, reg, "Purge.Me", testVersion(t, "1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
	}
	hook := nugetpackage.NewPurgeHook(f.store)
	if hook.Ecosystem() != ecosystem.NuGet {
		t.Fatalf("hook ecosystem = %q", hook.Ecosystem())
	}
	reg, err := f.regs.Get(ctx, f.tenant, f.a)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := hook.PurgeRegistry(ctx, reg); err != nil {
			t.Fatalf("PurgeRegistry: %v", err)
		}
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "purge.me"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Errorf("the purged registry still lists: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, "purge.me"); err != nil {
		t.Errorf("the other registry lost its rows: %v", err)
	}
	var left int
	if err := f.db.NewSelect().TableExpr("nuget_package_versions").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &left); err != nil || left != 0 {
		t.Errorf("%d version rows left for the purged registry, %v", left, err)
	}
}
