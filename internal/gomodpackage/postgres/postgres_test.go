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
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

const (
	modFoo = "example.com/acme/foo"
	modBar = "example.com/acme/bar"
)

// fixture is a fresh tenant with two hosted Go registries, and the store over
// a migrated database. KURRA_TEST_DATABASE_URL unset self-skips.
type fixture struct {
	store  *gomodpackagepg.Store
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
	slug := "gomod-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	create := func(slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.Go, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	return fixture{
		store: gomodpackagepg.New(database), tenant: tenant.ID, a: create("a"), b: create("b"),
		tombs: tombstonespg.New(database), db: database,
	}
}

func testVersion(version string) gomodpackage.Version {
	key, err := gomodpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	return gomodpackage.Version{Version: version, VersionKey: key, GoModContent: "module example.com/acme/foo\n", ContentDigest: "d", SizeBytes: 1}
}

func ok(context.Context) error { return nil }

// A failed store releases the claim with nothing committed, so a retry of the
// same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, modFoo); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("ListVersions after a failed upload: err = %v, want ErrNotFound", err)
	}
	var modules int
	if err := f.db.NewSelect().TableExpr("go_modules").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &modules); err != nil || modules != 0 {
		t.Fatalf("module rows after a failed first upload = %d, %v; want none", modules, err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), countingStore); !errors.Is(err, gomodpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// The pending row is the claim: while store runs, a second upload of the
// version is refused without calling store, and nothing is listed or served
// until the upload finishes.
func TestStore_PublishVersion_PendingClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() {
		defer wg.Done()
		_, _, firstErr = f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), func(context.Context) error {
		t.Error("store ran for a version whose claim is held")
		return nil
	}); !errors.Is(err, gomodpackage.ErrVersionPending) {
		t.Fatalf("second upload: err = %v, want ErrVersionPending", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, modFoo); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Errorf("a pending version is listed: err = %v", err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, modFoo, "v1.0.0"); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Errorf("a pending version is served: err = %v", err)
	}
	// A different version of the module is not held up.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v2.0.0+incompatible"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}

	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first upload: %v", firstErr)
	}
	if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, modFoo); err != nil || len(vs) != 2 {
		t.Fatalf("ListVersions = %d versions, %v; want 2", len(vs), err)
	}
}

// A claim reaped while its content was written makes the upload fail without
// publishing anything.
func TestStore_PublishVersion_ClaimLost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), func(ctx context.Context) error {
		_, err := f.db.ExecContext(ctx, "DELETE FROM go_module_versions WHERE registry_id = ?", f.a)
		return err
	})
	if !errors.Is(err, gomodpackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, modFoo, "v1.0.0"); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("a lost claim published: %v", err)
	}
}

// Rows are scoped by registry and tenant: the same module in two registries is
// two modules, and another tenant's registry id finds nothing.
func TestStore_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, modFoo); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("registry b sees registry a's module: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, modFoo, testVersion("v1.0.0"), ok); err != nil {
		t.Fatalf("the same version in another registry: %v", err)
	}
	const otherTenant = "00000000-0000-0000-0000-000000000000"
	if _, _, err := f.store.ListVersions(ctx, otherTenant, f.a, modFoo); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("another tenant finds the module: %v", err)
	}
	if _, err := f.store.GetVersion(ctx, otherTenant, f.a, modFoo, "v1.0.0"); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("another tenant gets the version: %v", err)
	}
}

// The rows carry the tenant and registry they belong to.
func TestStore_RowsCarryTenantAndRegistry(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modFoo, testVersion("v1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	var n int
	for _, table := range []string{"go_modules", "go_module_versions"} {
		if err := f.db.NewSelect().TableExpr(table).ColumnExpr("count(*)").
			Where("tenant_id = ? AND registry_id = ?", f.tenant, f.a).Scan(ctx, &n); err != nil || n != 1 {
			t.Fatalf("%s rows for the tenant and registry = %d, %v; want 1", table, n, err)
		}
	}
}

// Module paths are case sensitive: their escaped forms are distinct modules.
func TestStore_ModulePathCase(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "example.com/!acme/foo", testVersion("v1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "example.com/acme/foo", testVersion("v1.0.0"), ok); err != nil {
		t.Fatalf("the lowercase path is another module: %v", err)
	}
	if pkg, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, "example.com/!acme/foo"); err != nil || pkg.EscapedModule != "example.com/!acme/foo" || len(vs) != 1 {
		t.Fatalf("ListVersions = %+v, %d versions, %v", pkg, len(vs), err)
	}
}

// A tombstone on a module and version stops the version being uploaded again,
// in any spelling the canonical key folds together; other versions and other
// registries are not covered.
func TestStore_TombstoneRefusesReupload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, ecosystem.Go, modBar, "v1.0.0", tombstones.KindRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	called := false
	store := func(context.Context) error { called = true; return nil }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modBar, testVersion("v1.0.0"), store); !errors.Is(err, gomodpackage.ErrVersionRemoved) {
		t.Fatalf("upload of a tombstoned version: err = %v, want ErrVersionRemoved", err)
	}
	if called {
		t.Fatal("store ran for a tombstoned version")
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, modBar); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("a refused upload left a module: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, modBar, testVersion("v1.0.1"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, modBar, testVersion("v1.0.0"), ok); err != nil {
		t.Fatalf("another registry: %v", err)
	}
}

// A removed or purged version is neither listed nor served and its version is
// never uploaded again, even without a tombstone.
func TestStore_RemovedAndPurgedVersionsAreGone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i, state := range []string{gomodpackage.StateRemoved, gomodpackage.StatePurged} {
		mod := "example.com/gone/m" + strconv.Itoa(i)
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, mod, testVersion("v1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.ExecContext(ctx, "UPDATE go_module_versions SET state = ?, removed_at = now() WHERE registry_id = ? AND module_id IN (SELECT id FROM go_modules WHERE escaped_module = ?)", state, f.a, mod); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, mod); !errors.Is(err, gomodpackage.ErrNotFound) {
			t.Errorf("%s: ListVersions err = %v, want ErrNotFound", state, err)
		}
		if _, err := f.store.GetVersion(ctx, f.tenant, f.a, mod, "v1.0.0"); !errors.Is(err, gomodpackage.ErrNotFound) {
			t.Errorf("%s: GetVersion err = %v, want ErrNotFound", state, err)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, mod, testVersion("v1.0.0"), ok); !errors.Is(err, gomodpackage.ErrVersionRemoved) {
			t.Errorf("%s: reupload err = %v, want ErrVersionRemoved", state, err)
		}
	}
}

// Concurrent first uploads of one new module all succeed (the module row is
// created once); concurrent uploads of one version let exactly one through.
func TestStore_ConcurrentUploads(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const n = 8

	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.store.PublishVersion(ctx, f.tenant, f.a, "example.com/acme/concurrent", testVersion("v1.0."+strconv.Itoa(i)), ok)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("first upload %d: %v", i, err)
		}
	}
	if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, "example.com/acme/concurrent"); err != nil || len(vs) != n {
		t.Fatalf("ListVersions = %d versions, %v; want %d", len(vs), err, n)
	}

	wins := make([]bool, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "example.com/acme/same", testVersion("v1.0.0"), ok)
			switch {
			case err == nil:
				wins[i] = true
			case errors.Is(err, gomodpackage.ErrVersionExists), errors.Is(err, gomodpackage.ErrVersionPending):
			default:
				t.Errorf("upload %d: unexpected error %v", i, err)
			}
		}()
	}
	wg.Wait()
	won := 0
	for _, w := range wins {
		if w {
			won++
		}
	}
	if won != 1 {
		t.Fatalf("%d uploads of one version succeeded, want exactly 1", won)
	}
}

// Deleting a registry's rows removes its modules and versions and nothing of
// another registry, and can be repeated.
func TestStore_DeleteRegistryRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, reg, modFoo, testVersion("v1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
	}
	n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.a)
	if err != nil || n != 1 {
		t.Fatalf("DeleteRegistryRows = %d, %v; want 1", n, err)
	}
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.a); err != nil || n != 0 {
		t.Fatalf("second DeleteRegistryRows = %d, %v; want 0", n, err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, modFoo); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("registry a still has the module: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, modFoo); err != nil {
		t.Fatalf("registry b lost its module: %v", err)
	}
	var versions int
	if err := f.db.NewSelect().TableExpr("go_module_versions").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &versions); err != nil || versions != 0 {
		t.Fatalf("version rows of the deleted registry = %d, %v; want none", versions, err)
	}
}
