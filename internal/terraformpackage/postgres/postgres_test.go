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
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	terraformpackagepg "github.com/kurra-dev/kurra/internal/terraformpackage/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// fixture is a fresh tenant with two hosted Terraform registries, and the
// stores over a migrated database. KURRA_TEST_DATABASE_URL unset self-skips.
type fixture struct {
	store     *terraformpackagepg.Store
	providers *terraformpackagepg.ProviderStore
	tenant    string
	a, b      string // registry ids
	tombs     *tombstonespg.Store
	db        *bun.DB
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
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "tf-pkg-test-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "tf.test")
	create := func(slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	return fixture{
		store: terraformpackagepg.New(database), providers: terraformpackagepg.NewProviders(database), tenant: tenant.ID,
		a: create("tfa-" + suffix), b: create("tfb-" + suffix),
		tombs: tombstonespg.New(database), db: database,
	}
}

func testVersion(version string) terraformpackage.Version {
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		panic(err)
	}
	return terraformpackage.Version{Version: terraformpackage.DisplayVersion(version), VersionKey: key, ContentDigest: "d", SizeBytes: 1}
}

func ok(context.Context) error { return nil }

const (
	ns, name, sys = "acme", "vpc", "aws"
)

func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("ListVersions after a failed upload: err = %v, want ErrNotFound", err)
	}
	var modules int
	if err := f.db.NewSelect().TableExpr("terraform_module_packages").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &modules); err != nil || modules != 0 {
		t.Fatalf("module rows after a failed first upload = %d, %v; want none", modules, err)
	}

	calls := 0
	counting := func(context.Context) error { calls++; return nil }
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), counting); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), counting); !errors.Is(err, terraformpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// 1.0.0, v1.0.0 and 1.0.0+rebuild are one release: the second spelling is a
// duplicate, and the stored display keeps the first.
func TestStore_CanonicalVersionIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0+x"), ok); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0+y", "v1.0.0", "1.0.0"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion(v), ok); !errors.Is(err, terraformpackage.ErrVersionExists) {
			t.Errorf("publish %s: err = %v, want ErrVersionExists", v, err)
		}
	}
	_, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys)
	if err != nil || len(vs) != 1 || vs[0].Version != "1.0.0+x" || vs[0].VersionKey != "1.0.0" {
		t.Fatalf("ListVersions = %+v, %v; want one version 1.0.0+x (key 1.0.0)", vs, err)
	}
	if v, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); err != nil || v.Version != "1.0.0+x" {
		t.Fatalf("GetVersion by key = %+v, %v", v, err)
	}
}

func TestStore_PublishVersion_PendingClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() {
		defer wg.Done()
		_, _, firstErr = f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), func(context.Context) error {
		t.Error("store ran for a version whose claim is held")
		return nil
	}); !errors.Is(err, terraformpackage.ErrVersionPending) {
		t.Fatalf("second upload: err = %v, want ErrVersionPending", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Errorf("a pending version is listed: err = %v", err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Errorf("a pending version is served: err = %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("2.0.0"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}

	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first upload: %v", firstErr)
	}
	if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); err != nil || len(vs) != 2 {
		t.Fatalf("ListVersions = %d versions, %v; want 2", len(vs), err)
	}
}

func TestStore_PublishVersion_ClaimLost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), func(ctx context.Context) error {
		_, err := f.db.ExecContext(ctx, "DELETE FROM terraform_module_package_versions WHERE registry_id = ?", f.a)
		return err
	})
	if !errors.Is(err, terraformpackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("a lost claim published: %v", err)
	}
}

func TestStore_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("registry b sees registry a's module: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
		t.Fatalf("the same version in another registry: %v", err)
	}
	const otherTenant = "00000000-0000-0000-0000-000000000000"
	if _, _, err := f.store.ListVersions(ctx, otherTenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("another tenant finds the module: %v", err)
	}
	if _, err := f.store.GetVersion(ctx, otherTenant, f.a, ns, name, sys, "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("another tenant gets the version: %v", err)
	}
}

func TestStore_RowsCarryTenantAndRegistry(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	var n int
	for _, table := range []string{"terraform_module_packages", "terraform_module_package_versions"} {
		if err := f.db.NewSelect().TableExpr(table).ColumnExpr("count(*)").
			Where("tenant_id = ? AND registry_id = ?", f.tenant, f.a).Scan(ctx, &n); err != nil || n != 1 {
			t.Fatalf("%s rows for the tenant and registry = %d, %v; want 1", table, n, err)
		}
	}
}

// A tombstone on a module and release stops it being uploaded again, in any
// spelling the canonical key folds together; other releases and other
// registries are not covered.
func TestStore_TombstoneRefusesReupload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, ecosystem.Terraform, "acme/vpc/aws", "1.0.0", tombstones.KindRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	called := false
	store := func(context.Context) error { called = true; return nil }
	for _, v := range []string{"1.0.0", "v1.0.0", "1.0.0+rebuild"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion(v), store); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
			t.Fatalf("upload of tombstoned %s: err = %v, want ErrVersionRemoved", v, err)
		}
	}
	if called {
		t.Fatal("store ran for a tombstoned version")
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("a refused upload left a module: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, testVersion("1.0.1"), ok); err != nil {
		t.Fatalf("another version: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.b, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
		t.Fatalf("another registry: %v", err)
	}
}

func TestStore_RemovedAndPurgedVersionsAreGone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i, state := range []string{terraformpackage.StateRemoved, terraformpackage.StatePurged} {
		mod := "gone" + strconv.Itoa(i)
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, mod, sys, testVersion("1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.ExecContext(ctx, "UPDATE terraform_module_package_versions SET state = ?, removed_at = now() WHERE registry_id = ?", state, f.a); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, mod, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
			t.Errorf("%s: ListVersions err = %v, want ErrNotFound", state, err)
		}
		if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, mod, sys, "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
			t.Errorf("%s: GetVersion err = %v, want ErrNotFound", state, err)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, mod, sys, testVersion("1.0.0+again"), ok); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
			t.Errorf("%s: reupload err = %v, want ErrVersionRemoved", state, err)
		}
		if _, err := f.db.ExecContext(ctx, "DELETE FROM terraform_module_package_versions WHERE registry_id = ?", f.a); err != nil {
			t.Fatal(err)
		}
	}
}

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
			_, _, errs[i] = f.store.PublishVersion(ctx, f.tenant, f.a, ns, "concurrent", sys, testVersion("1.0."+strconv.Itoa(i)), ok)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("first upload %d: %v", i, err)
		}
	}
	if _, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, "concurrent", sys); err != nil || len(vs) != n {
		t.Fatalf("ListVersions = %d versions, %v; want %d", len(vs), err, n)
	}

	wins := make([]bool, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, "same", sys, testVersion("1.0.0"), ok)
			switch {
			case err == nil:
				wins[i] = true
			case errors.Is(err, terraformpackage.ErrVersionExists), errors.Is(err, terraformpackage.ErrVersionPending):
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

func TestStore_DeleteRegistryRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, reg, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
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
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("registry a still has the module: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, ns, name, sys); err != nil {
		t.Fatalf("registry b lost its module: %v", err)
	}
	var versions int
	if err := f.db.NewSelect().TableExpr("terraform_module_package_versions").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &versions); err != nil || versions != 0 {
		t.Fatalf("version rows of the deleted registry = %d, %v; want none", versions, err)
	}
}

// The purge hook of a purged registry deletes its module and provider rows
// and leaves every other registry alone.
func TestPurgeHook_DeletesModuleAndProviderRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, reg, ns, name, sys, testVersion("1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, reg, ns, "random", testProviderVersion("1.0.0"), ok); err != nil {
			t.Fatal(err)
		}
	}
	hook := terraformpackage.NewPurgeHook(f.store, f.providers)
	if hook.Ecosystem() != string(ecosystem.Terraform) {
		t.Fatalf("hook ecosystem = %q", hook.Ecosystem())
	}
	if err := hook.PurgeRegistry(ctx, registries.Registry{ID: f.a, TenantID: f.tenant, Ecosystem: ecosystem.Terraform}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("module of the purged registry survives: %v", err)
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("provider of the purged registry survives: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.b, ns, name, sys); err != nil {
		t.Fatalf("module of the other registry lost: %v", err)
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.b, ns, "random"); err != nil {
		t.Fatalf("provider of the other registry lost: %v", err)
	}
	var packages int
	if err := f.db.NewSelect().TableExpr("terraform_provider_packages").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Scan(ctx, &packages); err != nil || packages != 0 {
		t.Fatalf("package rows of the purged registry = %d, %v; want none", packages, err)
	}
}
