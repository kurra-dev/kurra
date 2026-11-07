package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	rpmpackagepg "github.com/kurra-dev/kurra/internal/rpmpackage/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type fixture struct {
	store    *rpmpackagepg.Store
	database *bun.DB
	tenant   string
	// registry and second are two hosted RPM registries of the tenant;
	// other is a registry of another tenant.
	registry, second, other string
	otherTenant             string
}

// setup creates a fresh tenant with two hosted RPM registries and a second
// tenant with one. KURRA_TEST_DATABASE_URL unset self-skips.
func setup(t *testing.T) fixture {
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
	tenants := tenancypg.New(database, rbacpg.New(database))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", "rpm-pkg-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	other, err := tenants.CreateTenant(ctx, organization.ID, "Other", "rpm-pkg-other-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	off := false
	create := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.RPM, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off})
		if err != nil {
			t.Fatalf("create registry %s: %v", slug, err)
		}
		return r.ID
	}
	return fixture{
		store: rpmpackagepg.New(database), database: database, tenant: tenant.ID,
		registry: create(tenant.ID, "one"), second: create(tenant.ID, "two"),
		other: create(other.ID, "one"), otherTenant: other.ID,
	}
}

func testPackage(t *testing.T, name string, epoch int) rpmpackage.Package {
	t.Helper()
	key, err := rpmpackage.VersionKey("1.0", "1", "x86_64")
	if err != nil {
		t.Fatal(err)
	}
	return rpmpackage.Package{
		Name: name, Epoch: epoch, Version: "1.0", Release: "1", Arch: "x86_64", VersionKey: key,
		Summary: "s", Description: "d", License: "MIT", BuildTime: time.Unix(1700000000, 0),
		SizeInstalled: 123, ContentDigest: "digest-" + name, SizeBytes: 456,
		Provides:    []rpmpackage.Dependency{{Name: name, Flags: rpmpackage.FlagEqual, Version: "1.0", Release: "1"}},
		Requires:    []rpmpackage.Dependency{{Name: "libc.so.6()(64bit)", Pre: true}},
		Files:       []rpmpackage.File{{Path: "/usr/bin/" + name}, {Path: "/usr/share/" + name, Kind: rpmpackage.FileDir}},
		Changelog:   []rpmpackage.ChangelogEntry{{Time: 1700000000, Author: "A <a@example.com>", Text: "- first"}},
		PublishedBy: "user-1",
	}
}

func noStore(context.Context) error { return nil }

func TestPublishPackage_RoundTripsEveryField(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	want := testPackage(t, "tool", 2)
	got, err := f.store.PublishPackage(ctx, f.tenant, f.registry, want, noStore)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != rpmpackage.StateReady || got.PendingSince != nil || got.ID == "" {
		t.Fatalf("published = %+v", got)
	}
	read, err := f.store.GetReady(ctx, f.tenant, f.registry, "tool", "1.0", "1", "x86_64")
	if err != nil {
		t.Fatal(err)
	}
	if read.Epoch != 2 || read.Summary != "s" || read.ContentDigest != "digest-tool" || read.SizeInstalled != 123 ||
		!read.BuildTime.Equal(want.BuildTime) || read.PublishedBy != "user-1" {
		t.Fatalf("read = %+v", read)
	}
	if len(read.Provides) != 1 || read.Provides[0].Name != "tool" || len(read.Requires) != 1 || !read.Requires[0].Pre ||
		len(read.Files) != 2 || read.Files[1].Kind != rpmpackage.FileDir || len(read.Changelog) != 1 {
		t.Fatalf("lists not kept: %+v", read)
	}
	if read.FileName() != "tool-1.0-1.x86_64.rpm" {
		t.Errorf("FileName = %q", read.FileName())
	}
}

func TestPackages_AreScopedByRegistryAndTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatal(err)
	}
	// The same package in a second registry and in another tenant's registry is independent.
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.second, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatalf("same package in a second registry: %v", err)
	}
	if _, err := f.store.PublishPackage(ctx, f.otherTenant, f.other, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatalf("same package in another tenant: %v", err)
	}
	for _, c := range []struct{ tenant, registry string }{{f.otherTenant, f.registry}, {f.tenant, f.other}} {
		if _, err := f.store.GetReady(ctx, c.tenant, c.registry, "tool", "1.0", "1", "x86_64"); !errors.Is(err, rpmpackage.ErrNotFound) {
			t.Errorf("GetReady across tenants = %v, want ErrNotFound", err)
		}
		if got, err := f.store.ListReady(ctx, c.tenant, c.registry); err != nil || len(got) != 0 {
			t.Errorf("ListReady across tenants = %d, %v", len(got), err)
		}
	}
	// A foreign tenant's registry id cannot be written to through this
	// tenant's id: the row would carry another tenant's registry.
	if _, err := f.store.Generation(ctx, f.otherTenant, f.registry); err != nil {
		t.Fatal(err)
	}
	if g, _ := f.store.Generation(ctx, f.otherTenant, f.registry); g != 0 {
		t.Errorf("another tenant reads generation %d of this registry", g)
	}
}

// Uniqueness ignores the epoch: dnf's file name has none.
func TestPublishPackage_EpochIsNotPartOfIdentity(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 1), noStore); !errors.Is(err, rpmpackage.ErrPackageExists) {
		t.Fatalf("same NVRA with another epoch = %v, want ErrPackageExists", err)
	}
}

func TestPublishPackage_FailedStoreLeavesNoClaim(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	boom := errors.New("storage down")
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), func(context.Context) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("PublishPackage = %v, want the storage error", err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatalf("publish after a failed attempt: %v", err)
	}
	if g, err := f.store.Generation(ctx, f.tenant, f.registry); err != nil || g != 1 {
		t.Fatalf("Generation = %d, %v, want 1: a failed upload does not count as a change", g, err)
	}
}

func TestPublishPackage_PendingClaimRefusesAConcurrentUpload(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	claimed := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), func(context.Context) error {
			close(claimed)
			<-release
			return nil
		})
		done <- err
	}()
	<-claimed
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); !errors.Is(err, rpmpackage.ErrPackagePending) {
		t.Fatalf("upload while another holds the claim = %v, want ErrPackagePending", err)
	}
	// A pending package is not listed or served.
	if got, _ := f.store.ListReady(ctx, f.tenant, f.registry); len(got) != 0 {
		t.Fatalf("a pending package is listed: %+v", got)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPublishPackage_ConcurrentSameFileNameHasOneWinner(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	const n = 8
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := testPackage(t, "tool", i) // different epochs, one file name
			_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, p, noStore)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, rpmpackage.ErrPackageExists), errors.Is(err, rpmpackage.ErrPackagePending):
			default:
				t.Errorf("uploader %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("winners = %d, want 1", wins.Load())
	}
}

// A removed package keeps its tombstone: the same name, version, release and
// architecture is never published again, whatever the epoch.
func TestPublishPackage_TombstonedPackageIsRefused(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	tombs := tombstonespg.New(f.database)
	if _, _, err := tombs.Add(ctx, f.tenant, f.registry, ecosystem.RPM, "tool", rpmpackage.TombstoneVersion("1.0", "1", "x86_64"), tombstones.KindRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 3), noStore); !errors.Is(err, rpmpackage.ErrPackageRemoved) {
		t.Fatalf("publish of a tombstoned package = %v, want ErrPackageRemoved", err)
	}
	// The tombstone is per registry.
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.second, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatalf("publish in another registry: %v", err)
	}
}

func TestListReady_IsInAFixedOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, name, 0), noStore); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.store.ListReady(ctx, f.tenant, f.registry)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Name)
	}
	if fmt.Sprint(names) != "[alpha mid zeta]" {
		t.Fatalf("order = %v", names)
	}
}

func newSnapshot(generation int64, pending bool) rpmpackage.NewSnapshot {
	return rpmpackage.NewSnapshot{
		BuiltGeneration: generation, Pending: pending,
		Build: func(revision int64) ([]byte, string, error) {
			return []byte("repomd " + strconv.FormatInt(revision, 10)), "sum" + strconv.FormatInt(revision, 10), nil
		},
	}
}

func TestSnapshots_ActiveReplacesActiveAndOnePerGeneration(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if g, err := f.store.CoveredGeneration(ctx, f.tenant, f.registry); err != nil || g != -1 {
		t.Fatalf("CoveredGeneration before any snapshot = %d, %v, want -1", g, err)
	}
	first, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(0, false))
	if err != nil || !created || first.Revision != 1 || first.State != rpmpackage.SnapshotActive || first.ActivatedAt == nil {
		t.Fatalf("first = %+v, created %v, err %v", first, created, err)
	}
	// A builder that lost the race for generation 0 records nothing.
	if _, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(0, false)); err != nil || created {
		t.Fatalf("second snapshot of one generation: created %v, err %v", created, err)
	}
	second, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(5, false))
	if err != nil || !created || second.Revision != 2 {
		t.Fatalf("second = %+v, created %v, err %v", second, created, err)
	}
	active, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry)
	if err != nil || active.Revision != 2 || string(active.Repomd) != "repomd 2" || active.RepomdSHA256 != "sum2" {
		t.Fatalf("active = %+v, %v", active, err)
	}
	if _, err := f.store.PendingSnapshot(ctx, f.tenant, f.registry); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("PendingSnapshot = %v, want ErrNotFound", err)
	}
	if g, _ := f.store.CoveredGeneration(ctx, f.tenant, f.registry); g != 5 {
		t.Fatalf("CoveredGeneration = %d, want 5", g)
	}
	// Nothing leaks across registries or tenants.
	if _, err := f.store.ActiveSnapshot(ctx, f.tenant, f.second); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("another registry's active snapshot = %v", err)
	}
	if _, err := f.store.ActiveSnapshot(ctx, f.otherTenant, f.registry); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("another tenant's active snapshot = %v", err)
	}
}

// A refresh records a snapshot of unchanged packages by advancing the change
// counter; one with a stale revision or counter records nothing.
func TestSnapshots_RefreshAdvancesTheCounterAndRecordsOne(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "alpha", 0), noStore); err != nil {
		t.Fatal(err)
	}
	gen, err := f.store.Generation(ctx, f.tenant, f.registry)
	if err != nil {
		t.Fatal(err)
	}
	first, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(gen, false))
	if err != nil || !created || first.BuiltBlocks != "" {
		t.Fatalf("first = %+v, created %v, err %v", first, created, err)
	}

	refresh := func(after, generation int64) rpmpackage.NewSnapshot {
		ns := newSnapshot(generation, false)
		ns.BuiltBlocks, ns.Refresh, ns.AfterRevision = "blocks", true, after
		return ns
	}
	var recorded atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, refresh(first.Revision, gen))
			if err != nil {
				t.Error(err)
			}
			if ok {
				recorded.Add(1)
			}
		}()
	}
	wg.Wait()
	if recorded.Load() != 1 {
		t.Fatalf("refreshes recorded = %d, want 1", recorded.Load())
	}
	active, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry)
	if err != nil || active.Revision != first.Revision+1 || active.BuiltGeneration != gen+1 || active.BuiltBlocks != "blocks" {
		t.Fatalf("active after the refresh = %+v, %v", active, err)
	}
	if g, _ := f.store.Generation(ctx, f.tenant, f.registry); g != gen+1 {
		t.Fatalf("Generation = %d, want %d", g, gen+1)
	}
	if g, _ := f.store.CoveredGeneration(ctx, f.tenant, f.registry); g != gen+1 {
		t.Fatalf("CoveredGeneration = %d, want %d", g, gen+1)
	}

	// A stale revision, or a package list read at an older counter, records
	// nothing.
	if _, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, refresh(first.Revision, gen+1)); err != nil || created {
		t.Fatalf("refresh after a stale revision: created %v, err %v", created, err)
	}
	if _, created, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, refresh(active.Revision, gen)); err != nil || created {
		t.Fatalf("refresh of a stale package list: created %v, err %v", created, err)
	}
}

func TestSnapshots_ConcurrentBuildersOfOneGenerationRecordOne(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var created atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(3, false))
			if err != nil {
				t.Error(err)
			}
			if ok {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("snapshots recorded = %d, want 1", created.Load())
	}
}

func TestSnapshots_PendingIsReplacedAndActivatedOnlyWhenLatest(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, 1, []byte("sig"), "k"); !errors.Is(err, rpmpackage.ErrNoPending) {
		t.Fatalf("ActivatePending with no snapshot at all = %v, want ErrNoPending", err)
	}
	one, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(1, true))
	if err != nil || one.State != rpmpackage.SnapshotPending || one.ActivatedAt != nil {
		t.Fatalf("one = %+v, %v", one, err)
	}
	if _, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatal("a pending snapshot is active")
	}
	two, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(2, true))
	if err != nil || two.Revision != 2 {
		t.Fatalf("two = %+v, %v", two, err)
	}
	pending, err := f.store.PendingSnapshot(ctx, f.tenant, f.registry)
	if err != nil || pending.Revision != 2 {
		t.Fatalf("pending = %+v, %v, want only the newest", pending, err)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, 1, []byte("sig"), "k"); !errors.Is(err, rpmpackage.ErrStalePending) {
		t.Fatalf("ActivatePending of the replaced snapshot = %v, want ErrStalePending", err)
	}
	if _, err := f.store.ActivatePending(ctx, f.otherTenant, f.registry, 2, []byte("sig"), "k"); !errors.Is(err, rpmpackage.ErrNoPending) {
		t.Fatalf("ActivatePending through another tenant = %v, want ErrNoPending", err)
	}
	activated, err := f.store.ActivatePending(ctx, f.tenant, f.registry, 2, []byte("sig"), "KEY")
	if err != nil || activated.State != rpmpackage.SnapshotActive || string(activated.Signature) != "sig" || activated.SignedBy != "KEY" {
		t.Fatalf("activated = %+v, %v", activated, err)
	}
	if _, err := f.store.PendingSnapshot(ctx, f.tenant, f.registry); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatal("the snapshot is still pending after it was activated")
	}

	// A later pending snapshot leaves the active one serving.
	if _, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(3, true)); err != nil {
		t.Fatal(err)
	}
	active, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry)
	if err != nil || active.Revision != 2 {
		t.Fatalf("active = %+v, %v, want revision 2 still", active, err)
	}
	recent, err := f.store.RecentSnapshots(ctx, f.tenant, f.registry, 10)
	if err != nil || len(recent) != 3 || recent[0].Revision != 3 || recent[2].State != rpmpackage.SnapshotRetired {
		t.Fatalf("recent = %+v, %v", recent, err)
	}
}

func TestDeleteRegistryRows_RemovesPackagesSnapshotsAndCounter(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.second, testPackage(t, "tool", 0), noStore); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, newSnapshot(1, false)); err != nil {
		t.Fatal(err)
	}
	n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry)
	if err != nil || n != 3 {
		t.Fatalf("DeleteRegistryRows = %d, %v, want a package, a snapshot and the counter", n, err)
	}
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil || n != 0 {
		t.Fatalf("again = %d, %v", n, err)
	}
	if got, _ := f.store.ListReady(ctx, f.tenant, f.second); len(got) != 1 {
		t.Fatal("another registry's package was deleted")
	}
	// Deleting through another tenant's id removes nothing.
	if n, err := f.store.DeleteRegistryRows(ctx, f.otherTenant, f.second); err != nil || n != 0 {
		t.Fatalf("cross-tenant delete = %d, %v", n, err)
	}
}
