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

	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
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
	store *composerpackagepg.Store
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
		store: composerpackagepg.New(database),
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
	tenant, err := e.ten.CreateTenant(ctx, organization.ID, "Acme", uniq("composer-pkg"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tenant.ID
}

func (e env) hostedRegistry(t *testing.T, tenantID string) string {
	t.Helper()
	slug := uniq("hosted")
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.Composer, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r.ID
}

func testVersion(t *testing.T, version string) composerpackage.Version {
	t.Helper()
	key, dev, err := composerpackage.ParseVersion(version)
	if err != nil {
		t.Fatalf("ParseVersion(%q): %v", version, err)
	}
	return composerpackage.Version{
		Version: version, VersionKey: key, Dev: dev,
		ComposerJSON:  map[string]any{"name": "acme/widgets"},
		ContentDigest: "d", ContentSHA1: "s", SizeBytes: 1,
	}
}

var noop = func(context.Context) error { return nil }

func (e env) publish(t *testing.T, tenantID, registryID, name, version string) {
	t.Helper()
	vendor, pkg, err := composerpackage.ParseName(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PublishVersion(context.Background(), tenantID, registryID, vendor, pkg, testVersion(t, version), noop); err != nil {
		t.Fatalf("publish %s %s: %v", name, version, err)
	}
}

// versionState reads a version row's state straight from the table.
func (e env) versionState(t *testing.T, registryID, version string) string {
	t.Helper()
	var state string
	err := e.db.NewRaw("SELECT state FROM composer_package_versions WHERE registry_id = ? AND version = ?", registryID, version).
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
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.0.0"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetPackage after a failed first upload: err = %v, want ErrNotFound (the name must not stay owned)", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.0.0"), countingStore); !errors.Is(err, composerpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// A failed upload of a second version leaves the package and its first
// version alone.
func TestStore_PublishVersion_FailedSecondVersionKeepsFirst(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "acme/widgets", "1.0.0")
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.1.0"), func(context.Context) error { return errors.New("write failed") })
	if err == nil {
		t.Fatal("expected the failure to surface")
	}
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil || len(versions) != 1 || versions[0].Version != "1.0.0" {
		t.Fatalf("versions = %+v, err = %v; want only 1.0.0", versions, err)
	}
}

// While an upload holds its claim the version is pending: reads do not see
// it, and a second upload of it is told to retry. Nothing is visible until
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
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.0.0"), func(context.Context) error {
			close(inStore)
			<-release
			return nil
		})
		done <- err
	}()
	<-inStore

	if got := e.versionState(t, registryID, "1.0.0"); got != composerpackage.StatePending {
		t.Fatalf("state while writing = %q, want pending", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "acme", "widgets", "1.0.0"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a pending version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("ListVersions with only a pending version: err = %v, want ErrNotFound", err)
	}
	called := false
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "v1.0.0"), func(context.Context) error { called = true; return nil })
	if !errors.Is(err, composerpackage.ErrVersionPending) || called {
		t.Fatalf("upload over a pending claim: err = %v, store called = %v; want ErrVersionPending without a write", err, called)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first upload: %v", err)
	}
	if got := e.versionState(t, registryID, "1.0.0"); got != composerpackage.StateReady {
		t.Fatalf("state after the write = %q, want ready", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "acme", "widgets", "1.0.0"); err != nil {
		t.Fatalf("GetVersion after upload: %v", err)
	}
}

// A claim that disappears before the upload finishes (reaped) is
// ErrClaimLost, and the version is not published.
func TestStore_ClaimLost(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, "1.0.0"), func(ctx context.Context) error {
		_, err := e.db.NewRaw("DELETE FROM composer_package_versions WHERE registry_id = ?", registryID).Exec(ctx)
		return err
	})
	if !errors.Is(err, composerpackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "acme", "widgets", "1.0.0"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetVersion: err = %v, want ErrNotFound", err)
	}
}

// Another spelling of a published version is the same version: a v prefix or
// padding zeros do not make a new one. A prerelease and a branch are
// different versions.
func TestStore_CanonicalVersionKey(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "acme/widgets", "1.0.0")
	for _, v := range []string{"v1.0.0", "1.0", "1.0.0.0"} {
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, v), noop)
		if !errors.Is(err, composerpackage.ErrVersionExists) {
			t.Fatalf("publish %s over 1.0.0: err = %v, want ErrVersionExists", v, err)
		}
	}
	e.publish(t, tenantID, registryID, "acme/widgets", "1.0.0-rc1")
	e.publish(t, tenantID, registryID, "acme/widgets", "dev-main")
	// A dev version is a branch: uploading it again supersedes the first.
	again := testVersion(t, "dev-main")
	again.ContentDigest = "e"
	_, published, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", again, noop)
	if err != nil || published.Supersedes != "d" {
		t.Fatalf("dev-main twice: err = %v, supersedes = %q, want the first upload superseded", err, published.Supersedes)
	}
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil {
		t.Fatal(err)
	}
	dev := 0
	for _, v := range versions {
		if v.Dev {
			dev++
		}
	}
	if len(versions) != 3 || dev != 1 {
		t.Fatalf("versions = %d (dev %d), want 3 with one dev", len(versions), dev)
	}
}

// Versions are listed oldest first and only ready ones are listed.
func TestStore_ListVersionsOrderAndState(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, v := range []string{"1.0.0", "0.9.0", "1.1.0"} {
		e.publish(t, tenantID, registryID, "acme/widgets", v)
	}
	if _, err := e.db.NewRaw("UPDATE composer_package_versions SET state = 'removed' WHERE registry_id = ? AND version = '0.9.0'", registryID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	pkg, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range versions {
		got = append(got, v.Version)
	}
	if len(got) != 2 || got[0] != "1.0.0" || got[1] != "1.1.0" {
		t.Fatalf("versions = %v, want [1.0.0 1.1.0] (upload order, removed hidden)", got)
	}
	if pkg.Vendor != "acme" || pkg.Name != "widgets" || pkg.RegistryID != registryID {
		t.Fatalf("package = %+v", pkg)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "acme", "widgets", "0.9.0"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a removed version: err = %v, want ErrNotFound", err)
	}
}

// The stored composer.json, digests and uploader come back as written.
func TestStore_VersionFieldsRoundTrip(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	v := testVersion(t, "2.0.0")
	v.ComposerJSON = map[string]any{"name": "acme/widgets", "require": map[string]any{"php": ">=8.1"}}
	v.ContentDigest, v.ContentSHA1, v.SizeBytes, v.PublishedBy = "abc", "def", 42, "user-1"
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", v, noop); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.GetVersion(ctx, tenantID, registryID, "acme", "widgets", "2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.VersionKey != "2.0.0.0" || got.ContentDigest != "abc" || got.ContentSHA1 != "def" || got.SizeBytes != 42 ||
		got.PublishedBy != "user-1" || got.State != composerpackage.StateReady || got.PendingSince != nil {
		t.Fatalf("version = %+v", got)
	}
	req, _ := got.ComposerJSON["require"].(map[string]any)
	if req["php"] != ">=8.1" {
		t.Fatalf("composer.json = %v", got.ComposerJSON)
	}
}

// The same name in two registries of a tenant is two independent packages,
// and a registry id of another tenant finds nothing.
func TestStore_RegistryAndTenantScoping(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	otherReg := e.hostedRegistry(t, otherTenant)
	ctx := context.Background()

	e.publish(t, tenantID, regA, "acme/widgets", "1.0.0")
	e.publish(t, tenantID, regB, "acme/widgets", "1.0.0") // not a duplicate: another registry
	e.publish(t, otherTenant, otherReg, "acme/widgets", "1.0.0")

	if _, err := e.store.GetVersion(ctx, tenantID, regB, "acme", "widgets", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, otherReg, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetPackage with another tenant's registry: err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetPackage(ctx, otherTenant, regA, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetPackage of A's registry as another tenant: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.ListVersions(ctx, otherTenant, regA, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("ListVersions of A's registry as another tenant: err = %v, want ErrNotFound", err)
	}
}

// A removed or purged version, or one with a tombstone, can never be
// published again, in any spelling. A dev version is never tombstoned.
func TestStore_RemovedAndTombstonedVersionsAreRefused(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, registryID, "acme/widgets", "1.0.0")
	e.publish(t, tenantID, registryID, "acme/widgets", "2.0.0")
	for _, c := range []struct{ version, state string }{{"1.0.0", "removed"}, {"2.0.0", "purged"}} {
		if _, err := e.db.NewRaw("UPDATE composer_package_versions SET state = ? WHERE registry_id = ? AND version = ?", c.state, registryID, c.version).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		for _, spelling := range []string{c.version, "v" + c.version} {
			called := false
			_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", testVersion(t, spelling), func(context.Context) error { called = true; return nil })
			if !errors.Is(err, composerpackage.ErrVersionRemoved) || called {
				t.Fatalf("publish %s over a %s version: err = %v, store called = %v; want ErrVersionRemoved without a write", spelling, c.state, err, called)
			}
		}
	}

	// A tombstone alone, with no row, also refuses, and leaves no package row.
	if _, _, err := e.tomb.Add(ctx, tenantID, registryID, ecosystem.Composer, "acme/ghost", "1.0.0", tombstones.KindPurged, "test", ""); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "ghost", testVersion(t, "v1.0"), noop)
	if !errors.Is(err, composerpackage.ErrVersionRemoved) {
		t.Fatalf("publish of a tombstoned version: err = %v, want ErrVersionRemoved", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "acme", "ghost"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("a refused upload left a package row behind: err = %v", err)
	}
}

// Of several concurrent uploads of one version exactly one wins and only its
// store callback runs; concurrent first uploads of a new name all find one
// package row.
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
			_, _, results[i] = e.store.PublishVersion(ctx, tenantID, registryID, "acme", "race", testVersion(t, "1.0.0"), func(context.Context) error {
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
		case errors.Is(err, composerpackage.ErrVersionExists), errors.Is(err, composerpackage.ErrVersionPending):
		default:
			t.Fatalf("uploader %d: %v", i, err)
		}
	}
	if won != 1 || writes.Load() != 1 {
		t.Fatalf("winners = %d, writes = %d, want exactly 1 each", won, writes.Load())
	}

	var wg2 sync.WaitGroup
	versions := []string{"1.0.0", "1.0.1", "1.0.2", "1.0.3"}
	errs := make([]error, len(versions))
	start2 := make(chan struct{})
	for i, v := range versions {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			_, _, errs[i] = e.store.PublishVersion(ctx, tenantID, registryID, "acme", "multi", testVersion(t, v), noop)
		}()
	}
	close(start2)
	wg2.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("publish %s: %v", versions[i], err)
		}
	}
	if _, got, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "multi"); err != nil || len(got) != len(versions) {
		t.Fatalf("versions = %d, err = %v; want %d", len(got), err, len(versions))
	}
}

// HostedNames matches "vendor/name" case-insensitively within the tenant, in
// any of its registries, and keys the result by the name as given.
func TestStore_HostedNames(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	e.publish(t, tenantID, regA, "acme/widgets", "1.0.0")
	e.publish(t, tenantID, regB, "acme/gadgets", "1.0.0")
	ctx := context.Background()

	got, err := e.store.HostedNames(ctx, tenantID, []string{"Acme/Widgets", "acme/gadgets", "psr/log"})
	if err != nil {
		t.Fatalf("HostedNames: %v", err)
	}
	if len(got) != 2 || !got["Acme/Widgets"] || !got["acme/gadgets"] {
		t.Fatalf("HostedNames = %v, want Acme/Widgets and acme/gadgets", got)
	}
	other, err := e.store.HostedNames(ctx, otherTenant, []string{"acme/widgets"})
	if err != nil {
		t.Fatalf("HostedNames other tenant: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("HostedNames for another tenant = %v, want none", other)
	}
}

// Deleting a registry's rows (the purge hook) removes its packages and
// versions and leaves other registries' alone; it can be repeated.
func TestStore_DeleteRegistryRows(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publish(t, tenantID, regA, "acme/widgets", "1.0.0")
	e.publish(t, tenantID, regA, "acme/gadgets", "1.0.0")
	e.publish(t, tenantID, regB, "acme/widgets", "1.0.0")

	hook := composerpackage.NewPurgeHook(e.store)
	purged := registries.Registry{ID: regA, TenantID: tenantID, Ecosystem: ecosystem.Composer}
	for range 2 {
		if err := hook.PurgeRegistry(ctx, purged); err != nil {
			t.Fatalf("PurgeRegistry: %v", err)
		}
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regA, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("purged registry still has a package: err = %v", err)
	}
	var left int
	if err := e.db.NewRaw("SELECT count(*) FROM composer_package_versions WHERE registry_id = ?", regA).Scan(ctx, &left); err != nil || left != 0 {
		t.Fatalf("version rows left = %d, err = %v", left, err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, regB, "acme", "widgets", "1.0.0"); err != nil {
		t.Fatalf("the other registry lost its package: %v", err)
	}
}
