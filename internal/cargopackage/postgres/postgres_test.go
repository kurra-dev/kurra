package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type env struct {
	db    *bun.DB
	store *cargopackagepg.Store
	regs  *registriespg.Store
	org   *orgpg.Store
	ten   *tenancypg.Store
	tomb  *tombstonespg.Store
}

// setup connects and migrates; KURRA_TEST_DATABASE_URL unset self-skips.
func setup(t *testing.T) env {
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
	return env{
		db:    database,
		store: cargopackagepg.New(database),
		regs:  registriespg.New(database, ""),
		org:   orgpg.New(database),
		ten:   tenancypg.New(database, rbacpg.New(database)),
		tomb:  tombstonespg.New(database),
	}
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (e env) tenant(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	organization, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := e.ten.CreateTenant(ctx, organization.ID, "Acme", uniq("cargo-pkg"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tenant.ID
}

func (e env) hostedRegistry(t *testing.T, tenantID string) string {
	t.Helper()
	slug := uniq("hosted")
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.Cargo, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r.ID
}

func testVersion(t *testing.T, version string) cargopackage.Version {
	t.Helper()
	key, err := cargopackage.ParseVersion(version)
	if err != nil {
		t.Fatalf("ParseVersion(%q): %v", version, err)
	}
	return cargopackage.Version{Version: version, VersionKey: key, Metadata: map[string]any{}, ContentDigest: "d", SizeBytes: 1}
}

var noop = func(context.Context) error { return nil }

func (e env) publish(t *testing.T, tenantID, registryID, name, version string) {
	t.Helper()
	if _, _, err := e.store.PublishVersion(context.Background(), tenantID, registryID, name, testVersion(t, version), noop); err != nil {
		t.Fatalf("publish %s %s: %v", name, version, err)
	}
}

// versionState reads a version row's state straight from the table.
func (e env) versionState(t *testing.T, registryID, version string) string {
	t.Helper()
	var state string
	err := e.db.NewRaw("SELECT state FROM cargo_package_versions WHERE registry_id = ? AND version = ?", registryID, version).
		Scan(context.Background(), &state)
	if err != nil {
		t.Fatalf("read state of %s: %v", version, err)
	}
	return state
}

// A failed store releases the claim with nothing committed, so a retry of the
// same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetPackage after a failed first publish: err = %v, want ErrNotFound (the name must not stay owned)", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), countingStore); !errors.Is(err, cargopackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// A failed publish of a second version leaves the crate and its first version
// alone.
func TestStore_PublishVersion_FailedSecondVersionKeepsFirst(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "left-pad", "1.0.0")
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.1.0"), func(context.Context) error { return errors.New("write failed") })
	if err == nil {
		t.Fatal("expected the failure to surface")
	}
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "left-pad")
	if err != nil || len(versions) != 1 || versions[0].Version != "1.0.0" {
		t.Fatalf("versions = %+v, err = %v; want only 1.0.0", versions, err)
	}
}

// While a publish holds its claim the version is pending: reads do not see
// it, and a second publish of it is told to retry. Nothing is visible until
// the claim turns ready.
func TestStore_PendingClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	inStore := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), func(context.Context) error {
			close(inStore)
			<-release
			return nil
		})
		done <- err
	}()
	<-inStore

	if got := e.versionState(t, registryID, "1.0.0"); got != cargopackage.StatePending {
		t.Fatalf("state while writing = %q, want pending", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetVersion of a pending version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.ListVersions(ctx, tenantID, registryID, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("ListVersions with only a pending version: err = %v, want ErrNotFound", err)
	}
	called := false
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0+other"), func(context.Context) error { called = true; return nil })
	if !errors.Is(err, cargopackage.ErrVersionPending) || called {
		t.Fatalf("publish over a pending claim: err = %v, store called = %v; want ErrVersionPending without a write", err, called)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first publish: %v", err)
	}
	if got := e.versionState(t, registryID, "1.0.0"); got != cargopackage.StateReady {
		t.Fatalf("state after the write = %q, want ready", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("GetVersion after publish: %v", err)
	}
}

// A claim that disappears before the publish finishes (reaped) is
// ErrClaimLost, and the version is not published.
func TestStore_ClaimLost(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), func(ctx context.Context) error {
		_, err := e.db.NewRaw("DELETE FROM cargo_package_versions WHERE registry_id = ?", registryID).Exec(ctx)
		return err
	})
	if !errors.Is(err, cargopackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetVersion: err = %v, want ErrNotFound", err)
	}
}

// Another spelling of a published version is the same version: build metadata
// does not make a new one.
func TestStore_CanonicalVersionKey(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "left-pad", "1.0.0+a")
	for _, v := range []string{"1.0.0", "1.0.0+b"} {
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, v), noop)
		if !errors.Is(err, cargopackage.ErrVersionExists) {
			t.Fatalf("publish %s over 1.0.0+a: err = %v, want ErrVersionExists", v, err)
		}
	}
	// A prerelease is a different version.
	e.publish(t, tenantID, registryID, "left-pad", "1.0.0-rc.1")
}

// Crate names are one crate under case and '-'/'_' folding; the first
// spelling is the crate's name.
func TestStore_NameEquivalence(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "My_Crate", "1.0.0")
	e.publish(t, tenantID, registryID, "my-crate", "1.1.0")
	pkg, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "MY-CRATE")
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if pkg.Name != "My_Crate" || len(versions) != 2 {
		t.Fatalf("crate = %q with %d versions, want My_Crate with 2", pkg.Name, len(versions))
	}
	for _, spelling := range []string{"my_crate", "MY_CRATE", "my-crate"} {
		if _, err := e.store.GetVersion(ctx, tenantID, registryID, spelling, "1.0.0"); err != nil {
			t.Errorf("GetVersion under spelling %q: %v", spelling, err)
		}
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "mycrate"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("mycrate is a different crate: err = %v", err)
	}
}

// Versions are ordered oldest first; ready and removed ones are listed (the
// index shows a removed one as yanked) and a removed one is not served.
func TestStore_ListVersionsOrderAndState(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, v := range []string{"1.0.0", "0.9.0", "1.1.0"} {
		e.publish(t, tenantID, registryID, "left-pad", v)
	}
	if _, err := e.db.NewRaw("UPDATE cargo_package_versions SET state = 'removed' WHERE registry_id = ? AND version = '0.9.0'", registryID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "left-pad")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range versions {
		got = append(got, v.Version+"/"+v.State)
	}
	if len(got) != 3 || got[0] != "1.0.0/ready" || got[1] != "0.9.0/removed" || got[2] != "1.1.0/ready" {
		t.Fatalf("versions = %v, want [1.0.0/ready 0.9.0/removed 1.1.0/ready] (publish order)", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "0.9.0"); !errors.Is(err, cargopackage.ErrRemoved) {
		t.Fatalf("GetVersion of a removed version: err = %v, want ErrRemoved", err)
	}
}

// The same crate name in two registries of a tenant is two independent
// crates, and a registry id of another tenant finds nothing.
func TestStore_RegistryAndTenantScoping(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	otherReg := e.hostedRegistry(t, otherTenant)
	ctx := context.Background()

	e.publish(t, tenantID, regA, "left-pad", "1.0.0")
	e.publish(t, tenantID, regB, "left-pad", "1.0.0") // not a duplicate: another registry
	e.publish(t, otherTenant, otherReg, "left-pad", "1.0.0")

	if _, _, err := e.store.SetYanked(ctx, tenantID, regA, "left-pad", "1.0.0", true); err != nil {
		t.Fatal(err)
	}
	if v, err := e.store.GetVersion(ctx, tenantID, regB, "left-pad", "1.0.0"); err != nil || v.Yanked {
		t.Fatalf("registry B version after yanking A's: %+v, %v; want untouched", v, err)
	}
	if v, err := e.store.GetVersion(ctx, otherTenant, otherReg, "left-pad", "1.0.0"); err != nil || v.Yanked {
		t.Fatalf("other tenant's version: %+v, %v; want untouched", v, err)
	}
	// Another tenant's registry id, used with this tenant's id, finds nothing.
	if _, err := e.store.GetPackage(ctx, tenantID, otherReg, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetPackage with another tenant's registry: err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetPackage(ctx, otherTenant, regA, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetPackage of A's registry as another tenant: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.SetYanked(ctx, otherTenant, regA, "left-pad", "1.0.0", true); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("SetYanked of A's registry as another tenant: err = %v, want ErrNotFound", err)
	}
}

func TestStore_YankAndUnyank(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "left-pad", "1.0.0")
	revision := func() int64 {
		t.Helper()
		pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
		if err != nil {
			t.Fatal(err)
		}
		return pkg.Revision
	}
	published := revision()
	if v, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "left-pad", "1.0.0", true); err != nil || !v.Yanked || !changed {
		t.Fatalf("yank: %+v, %v, %v", v, changed, err)
	}
	if got := revision(); got != published+1 {
		t.Fatalf("revision after yank = %d, want %d", got, published+1)
	}
	if v, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "left-pad", "1.0.0", true); err != nil || !v.Yanked || changed {
		t.Fatalf("yank again: %+v, %v, %v; want no change", v, changed, err)
	}
	if got := revision(); got != published+1 {
		t.Fatalf("a no-op yank changed the revision to %d", got)
	}
	if v, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil || !v.Yanked {
		t.Fatalf("a yanked version is still served: %+v, %v", v, err)
	}
	if v, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "left-pad", "1.0.0", false); err != nil || v.Yanked || !changed {
		t.Fatalf("unyank: %+v, %v, %v", v, changed, err)
	}
	if got := revision(); got != published+2 {
		t.Fatalf("revision after unyank = %d, want %d", got, published+2)
	}
	for _, c := range []struct{ name, version string }{{"left-pad", "9.9.9"}, {"nope", "1.0.0"}} {
		if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, c.name, c.version, true); !errors.Is(err, cargopackage.ErrNotFound) {
			t.Fatalf("yank %s %s: err = %v, want ErrNotFound", c.name, c.version, err)
		}
	}
}

// A removed or purged version, or one with a tombstone, can never be
// published again, in any spelling.
func TestStore_RemovedAndTombstonedVersionsAreRefused(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "left-pad", "1.0.0")
	e.publish(t, tenantID, registryID, "left-pad", "2.0.0")
	for _, c := range []struct{ version, state string }{{"1.0.0", "removed"}, {"2.0.0", "purged"}} {
		if _, err := e.db.NewRaw("UPDATE cargo_package_versions SET state = ? WHERE registry_id = ? AND version = ?", c.state, registryID, c.version).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		for _, spelling := range []string{c.version, c.version + "+x"} {
			called := false
			_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, spelling), func(context.Context) error { called = true; return nil })
			if !errors.Is(err, cargopackage.ErrVersionRemoved) || called {
				t.Fatalf("publish %s over a %s version: err = %v, store called = %v; want ErrVersionRemoved without a write", spelling, c.state, err, called)
			}
		}
	}

	// A tombstone alone, with no row, also refuses.
	if _, _, err := e.tomb.Add(ctx, tenantID, registryID, ecosystem.Cargo, "ghost", "1.0.0", tombstones.KindPurged, "test", ""); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "Ghost", testVersion(t, "1.0.0"), noop)
	if !errors.Is(err, cargopackage.ErrVersionRemoved) {
		t.Fatalf("publish of a tombstoned version: err = %v, want ErrVersionRemoved", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "ghost"); err == nil {
		// The claim failed, so the crate row created for it stays only if it
		// has other versions; here it was created in the refused transaction.
		t.Fatal("a refused publish left a crate row behind")
	}
}

// Of several concurrent publishes of one version exactly one wins and only
// its store callback runs; concurrent first publishes of a new name all find
// one crate row.
func TestStore_ConcurrentPublishes(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	const n = 8

	var writes atomic.Int32
	results := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, results[i] = e.store.PublishVersion(ctx, tenantID, registryID, "race-pad", testVersion(t, "1.0.0"), func(context.Context) error {
				writes.Add(1)
				time.Sleep(20 * time.Millisecond)
				return nil
			})
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for i, err := range results {
		switch {
		case err == nil:
			won++
		case errors.Is(err, cargopackage.ErrVersionExists), errors.Is(err, cargopackage.ErrVersionPending):
		default:
			t.Fatalf("publisher %d: %v", i, err)
		}
	}
	if won != 1 || writes.Load() != 1 {
		t.Fatalf("winners = %d, writes = %d, want exactly 1 each", won, writes.Load())
	}

	// Different versions of a new name at once: one crate row, all versions.
	var wg2 sync.WaitGroup
	versions := []string{"1.0.0", "1.0.1", "1.0.2", "1.0.3"}
	errs := make([]error, len(versions))
	start2 := make(chan struct{})
	for i, v := range versions {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			_, _, errs[i] = e.store.PublishVersion(ctx, tenantID, registryID, "multi-pad", testVersion(t, v), noop)
		}()
	}
	close(start2)
	wg2.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("publish %s: %v", versions[i], err)
		}
	}
	if _, got, err := e.store.ListVersions(ctx, tenantID, registryID, "multi-pad"); err != nil || len(got) != len(versions) {
		t.Fatalf("versions = %d, err = %v; want %d", len(got), err, len(versions))
	}
}

// Deleting a registry's rows (the purge hook) removes its crates and
// versions and leaves other registries' alone; it can be repeated.
func TestStore_DeleteRegistryRows(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, regA, "left-pad", "1.0.0")
	e.publish(t, tenantID, regA, "right-pad", "1.0.0")
	e.publish(t, tenantID, regB, "left-pad", "1.0.0")

	hook := cargopackage.NewPurgeHook(e.store)
	purged := registries.Registry{ID: regA, TenantID: tenantID, Ecosystem: ecosystem.Cargo}
	for range 2 {
		if err := hook.PurgeRegistry(ctx, purged); err != nil {
			t.Fatalf("PurgeRegistry: %v", err)
		}
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regA, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("purged registry still has a crate: err = %v", err)
	}
	var left int
	if err := e.db.NewRaw("SELECT count(*) FROM cargo_package_versions WHERE registry_id = ?", regA).Scan(ctx, &left); err != nil || left != 0 {
		t.Fatalf("version rows left = %d, err = %v", left, err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, regB, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("the other registry lost its crate: %v", err)
	}
}
