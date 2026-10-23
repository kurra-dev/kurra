package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// fixture is a fresh tenant with two hosted RubyGems registries, and the store
// over a migrated database. KURRA_TEST_DATABASE_URL unset self-skips.
type fixture struct {
	store  *rubygemspackagepg.Store
	tenant string
	a, b   string // registry ids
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
	slug := "rubygems-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	create := func(slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.RubyGems, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	return fixture{
		store: rubygemspackagepg.New(database), tenant: tenant.ID, a: create("a"), b: create("b"),
		tombs: tombstonespg.New(database), db: database,
	}
}

func testVersion(version, platform string) rubygemspackage.Version {
	key, err := rubygemspackage.ParseVersion(version, platform)
	if err != nil {
		panic(err)
	}
	return rubygemspackage.Version{Version: version, Platform: platform, VersionKey: key, ContentDigest: "d", SizeBytes: 1}
}

func ok(context.Context) error { return nil }

// A failed store releases the claim with nothing committed, so a retry of the
// same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme-widgets", testVersion("1.0.0", "ruby"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "acme-widgets"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("ListVersions after a failed push: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme-widgets", testVersion("1.0.0", "ruby"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme-widgets", testVersion("1.0.0", "ruby"), countingStore); !errors.Is(err, rubygemspackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// The pending row is the claim: while store runs, a second push of the version
// is refused without calling store, and nothing is listed or downloadable until
// the push finishes.
func TestStore_PublishVersion_PendingClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() {
		defer wg.Done()
		_, _, firstErr = f.store.PublishVersion(ctx, f.tenant, f.a, "pend", testVersion("1.0.0", "ruby"), func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "pend", testVersion("1.0", "ruby"), func(context.Context) error {
		t.Error("store ran for a version whose claim is held")
		return nil
	}); !errors.Is(err, rubygemspackage.ErrVersionPending) {
		t.Fatalf("second push: err = %v, want ErrVersionPending (1.0 is 1.0.0)", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "pend"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Errorf("a pending version is listed: err = %v", err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "pend-1.0.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Errorf("a pending version is downloadable: err = %v", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "pend", "1.0.0", "", "tester", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Errorf("a pending version can be removed: err = %v", err)
	}
	// A different version of the gem is not held up.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "pend", testVersion("2.0.0", "ruby"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}

	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first push: %v", firstErr)
	}
	if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, "pend"); err != nil || len(vs) != 2 {
		t.Fatalf("ListVersions = %d versions, %v; want 2", len(vs), err)
	}
}

// Rows are scoped by registry and tenant: the same gem in two registries is two
// gems, and another tenant's registry id finds nothing.
func TestStore_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "same", testVersion("1.0.0", "ruby"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, "same"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("registry b sees registry a's gem: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, "same", testVersion("1.0.0", "ruby"), ok); err != nil {
		t.Fatalf("the same version in another registry: %v", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "same", "1.0.0", "ruby", "tester", ""); err != nil {
		t.Fatal(err)
	}
	if _, vs, _ := f.store.ListVersions(ctx, f.tenant, f.b, "same"); len(vs) != 1 || vs[0].Removed() {
		t.Fatalf("removing in registry a changed registry b: %+v", vs)
	}
	if _, _, err := f.store.RemoveVersion(ctx, "00000000-0000-0000-0000-000000000000", f.b, "same", "1.0.0", "ruby", "tester", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("another tenant removes registry b's version: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, "00000000-0000-0000-0000-000000000000", f.a, "same"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("another tenant finds the gem: %v", err)
	}
	if all, _ := f.store.ListAllVersions(ctx, "00000000-0000-0000-0000-000000000000", f.a); len(all) != 0 {
		t.Fatalf("another tenant lists %d versions", len(all))
	}
	if _, err := f.store.GetByFilename(ctx, "00000000-0000-0000-0000-000000000000", f.a, "same-1.0.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("another tenant downloads the gem: %v", err)
	}
}

// Versions and platforms: 1.0 and 1.0.0 are one version, a platform is part of
// the identity, and the filename is matched against the whole name.
func TestStore_CanonicalVersionsAndPlatforms(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gem-x", testVersion("1.0.0", "ruby"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gem-x", testVersion("1.0", "ruby"), ok); !errors.Is(err, rubygemspackage.ErrVersionExists) {
		t.Fatalf("1.0 after 1.0.0: err = %v, want ErrVersionExists", err)
	}
	for _, platform := range []string{"java", "x86_64-linux", "universal-darwin-20"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gem-x", testVersion("1.0.0", platform), ok); err != nil {
			t.Fatalf("platform %s: %v", platform, err)
		}
	}
	for filename, platform := range map[string]string{
		"gem-x-1.0.0.gem":                     "ruby",
		"gem-x-1.0.0-java.gem":                "java",
		"gem-x-1.0.0-universal-darwin-20.gem": "universal-darwin-20",
	} {
		nv, err := f.store.GetByFilename(ctx, f.tenant, f.a, filename)
		if err != nil || nv.Platform != platform || nv.Name != "gem-x" {
			t.Fatalf("GetByFilename(%s) = %+v, %v; want platform %s", filename, nv, err, platform)
		}
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "gem-x-1.0.0-linux.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("a filename no row builds: %v", err)
	}
	// Remove by another spelling of the version: the pure-ruby build only.
	if _, v, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "gem-x", "1.0", "", "tester", "gem yank"); err != nil || v.Version != "1.0.0" || v.Platform != "ruby" || !v.Removed() || v.RemovedBy != "tester" {
		t.Fatalf("RemoveVersion(1.0) = %+v, %v", v, err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "gem-x-1.0.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("a removed version is downloadable: %v", err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "gem-x-1.0.0-java.gem"); err != nil {
		t.Fatalf("removing the ruby build removed the java build: %v", err)
	}
	if tombstoned, err := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.RubyGems, "gem-x", rubygemspackage.TombstoneVersion("1.0", "ruby")); err != nil || !tombstoned {
		t.Fatalf("a removal left no tombstone: %v, %v", tombstoned, err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "gem-x", "1.0.0", "ruby", "tester", ""); !errors.Is(err, rubygemspackage.ErrRemoved) {
		t.Fatalf("a second removal: err = %v, want ErrRemoved", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "gem-x", "not a version", "", "tester", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of an unparsable version: %v", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "gem-x", "9.9.9", "", "tester", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of an unknown version: %v", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "no-such-gem", "1.0.0", "", "tester", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of an unknown gem: %v", err)
	}
}

// Gem names are case-insensitive and keep the first spelling; another letter
// case of a gem that exists is refused.
func TestStore_NameCase(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "MyGem", testVersion("1.0.0", "ruby"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "mygem", testVersion("2.0.0", "ruby"), ok); !errors.Is(err, rubygemspackage.ErrNameTaken) {
		t.Fatalf("another letter case: err = %v, want ErrNameTaken", err)
	}
	if pkg, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "mygem"); err != nil || pkg.Name != "MyGem" {
		t.Fatalf("lookup by another case = %+v, %v; want the first spelling", pkg, err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "MyGem", testVersion("2.0.0", "ruby"), ok); err != nil {
		t.Fatalf("the same spelling: %v", err)
	}
}

// A removed or purged version, and a tombstone on its name and version, stop
// the same version being pushed again. Another platform is not covered.
func TestStore_TombstoneRefusesRepush(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, ecosystem.RubyGems, "gone", rubygemspackage.TombstoneVersion("1.0.0", "ruby"), tombstones.KindRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	called := false
	store := func(context.Context) error { called = true; return nil }
	for _, v := range []string{"1.0.0", "1.0"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gone", testVersion(v, "ruby"), store); !errors.Is(err, rubygemspackage.ErrVersionRemoved) {
			t.Fatalf("push of %s: err = %v, want ErrVersionRemoved", v, err)
		}
	}
	if called {
		t.Fatal("store ran for a tombstoned version")
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "gone"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("a refused push left a gem: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "gone", testVersion("1.0.0", "java"), ok); err != nil {
		t.Fatalf("another platform: %v", err)
	}
	// The tombstone is per registry.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, "gone", testVersion("1.0.0", "ruby"), ok); err != nil {
		t.Fatalf("another registry: %v", err)
	}
}

// A removed or purged version is listed only as removed, is not downloadable
// or removable again, and its name, version and platform cannot be pushed
// again, even without a tombstone.
func TestStore_RemovedAndPurgedVersionsAreGone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, state := range []string{rubygemspackage.StateRemoved, rubygemspackage.StatePurged} {
		name := "gone-" + state
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, name, testVersion("1.0.0", "ruby"), ok); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.ExecContext(ctx, "UPDATE rubygems_package_versions SET state = ?, removed_at = now() WHERE registry_id = ? AND package_id IN (SELECT id FROM rubygems_packages WHERE name = ?)", state, f.a, name); err != nil {
			t.Fatal(err)
		}
		if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, name); err != nil || len(vs) != 1 || !vs[0].Removed() {
			t.Errorf("%s: ListVersions = %+v, %v; want the version listed as removed", state, vs, err)
		}
		if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, name+"-1.0.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
			t.Errorf("%s: GetByFilename err = %v, want ErrNotFound", state, err)
		}
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, name, "1.0.0", "", "tester", ""); !errors.Is(err, rubygemspackage.ErrRemoved) {
			t.Errorf("%s: RemoveVersion err = %v, want ErrRemoved", state, err)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, name, testVersion("1.0", "ruby"), ok); !errors.Is(err, rubygemspackage.ErrVersionRemoved) {
			t.Errorf("%s: repush err = %v, want ErrVersionRemoved", state, err)
		}
	}
	all, err := f.store.ListAllVersions(ctx, f.tenant, f.a)
	if err != nil || len(all) != 2 || !all[0].Removed() || !all[1].Removed() {
		t.Errorf("ListAllVersions = %+v, %v; want the two removed versions", all, err)
	}
}

// Concurrent first pushes of one new gem all succeed (the gem row is created
// once); concurrent pushes of one version let exactly one through.
func TestStore_ConcurrentPushes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const n = 8

	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.store.PublishVersion(ctx, f.tenant, f.a, "concurrent", testVersion("1.0."+strconv.Itoa(i), "ruby"), ok)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("push %d: %v", i, err)
		}
	}

	wins := 0
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.store.PublishVersion(ctx, f.tenant, f.a, "contested", testVersion("1.0.0", "ruby"), ok)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, rubygemspackage.ErrVersionExists), errors.Is(err, rubygemspackage.ErrVersionPending):
		default:
			t.Fatalf("push %d: unexpected %v", i, err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d pushes of one version succeeded, want 1", wins)
	}
}

// Purging a registry's rows leaves another registry's alone, and repeats.
func TestStore_DeleteRegistryRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, reg, "gem-d", testVersion("1.0.0", "ruby"), ok); err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.a)
	if err != nil || n != 1 {
		t.Fatalf("DeleteRegistryRows = %d, %v; want 1", n, err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "gem-d"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("rows of the purged registry remain: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, "gem-d"); err != nil {
		t.Fatalf("rows of the other registry were deleted: %v", err)
	}
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.a); err != nil || n != 0 {
		t.Fatalf("second DeleteRegistryRows = %d, %v; want 0", n, err)
	}
	// A registry id of another tenant deletes nothing.
	if n, err := f.store.DeleteRegistryRows(ctx, "00000000-0000-0000-0000-000000000000", f.b); err != nil || n != 0 {
		t.Fatalf("DeleteRegistryRows for another tenant = %d, %v; want 0", n, err)
	}
}

// ListAllVersions orders by gem then oldest first and lists ready versions only.
func TestStore_ListAllVersionsOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, p := range []struct{ name, version string }{{"zeta", "1.0.0"}, {"Alpha", "1.0.0"}, {"Alpha", "2.0.0"}, {"zeta", "0.5.0"}} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, p.name, testVersion(p.version, "ruby"), ok); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	all, err := f.store.ListAllVersions(ctx, f.tenant, f.a)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, nv := range all {
		got = append(got, nv.Name+" "+nv.Version.Version)
	}
	want := []string{"Alpha 1.0.0", "Alpha 2.0.0", "zeta 1.0.0", "zeta 0.5.0"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
