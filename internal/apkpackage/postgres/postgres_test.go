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

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	apkpackagepg "github.com/kurra-dev/kurra/internal/apkpackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type fixture struct {
	store    *apkpackagepg.Store
	database *bun.DB
	tenant   string
	// registry and second are two hosted apk registries of the tenant; other
	// is a registry of another tenant.
	registry, second, other string
	otherTenant             string
}

// setup creates a fresh tenant with two hosted apk registries and a second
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
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", "apk-pkg-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	other, err := tenants.CreateTenant(ctx, organization.ID, "Other", "apk-pkg-other-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	off := false
	create := func(tenantID, slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Apk, Kind: registries.KindHosted, Slug: slug, DisplayName: slug, StrictMode: &off})
		if err != nil {
			t.Fatalf("create registry %s: %v", slug, err)
		}
		return r.ID
	}
	return fixture{
		store: apkpackagepg.New(database), database: database, tenant: tenant.ID,
		registry: create(tenant.ID, "one"), second: create(tenant.ID, "two"),
		other: create(other.ID, "one"), otherTenant: other.ID,
	}
}

var (
	edgeMain   = apkpackage.RepoRef{Branch: "edge", Repo: "main", Arch: "x86_64"}
	edgeComm   = apkpackage.RepoRef{Branch: "edge", Repo: "community", Arch: "x86_64"}
	v320Main   = apkpackage.RepoRef{Branch: "v3.20", Repo: "main", Arch: "x86_64"}
	edgeMainAA = apkpackage.RepoRef{Branch: "edge", Repo: "main", Arch: "aarch64"}
)

func pkg(t *testing.T, name, version, arch string) apkpackage.Package {
	t.Helper()
	key, err := apkpackage.VersionKey(version)
	if err != nil {
		t.Fatal(err)
	}
	return apkpackage.Package{
		Name: name, Version: version, VersionKey: key, Arch: arch,
		Checksum: "Q1" + name + version + arch, SHA256: "sha256-" + name + version + arch, SizeBytes: 10,
		SignatureKey: "k.rsa.pub", PublishedBy: "user-1",
		Entry: apkfile.IndexEntry{Checksum: "Q1" + name, Name: name, Version: version, Arch: arch, Size: 10, Depends: []string{"so:libc.musl-x86_64.so.1"}, Description: "d"},
	}
}

func publish(t *testing.T, f fixture, registry string, p apkpackage.Package, repos ...apkpackage.RepoRef) apkpackage.Package {
	t.Helper()
	got, err := f.store.PublishPackage(context.Background(), f.tenant, registry, repos, p)
	if err != nil {
		t.Fatalf("publish %s %s: %v", p.Name, p.Version, err)
	}
	return got
}

func names(listed []apkpackage.Package) []string {
	var out []string
	for _, l := range listed {
		out = append(out, l.Name+"="+l.Version+"@"+l.Arch)
	}
	return out
}

func generation(t *testing.T, f fixture, registry string, repo apkpackage.RepoRef) int64 {
	t.Helper()
	r, err := f.store.GetRepo(context.Background(), f.tenant, registry, repo)
	if err != nil {
		t.Fatalf("GetRepo %s: %v", repo, err)
	}
	return r.Generation
}

func TestPublishPackage_RoundTripsAndListsInTheRepository(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	want := pkg(t, "tool", "1.0-r0", "x86_64")
	got := publish(t, f, f.registry, want, edgeMain)
	if got.ID == "" || got.StorageKey != apkpackage.PoolKey(f.registry, want.SHA256) {
		t.Fatalf("published = %+v", got)
	}
	read, err := f.store.GetPackage(ctx, f.tenant, f.registry, apkpackage.PackageRef{Name: "tool", Version: "1.0-r0", Arch: "x86_64"})
	if err != nil {
		t.Fatal(err)
	}
	if read.Checksum != want.Checksum || read.SHA256 != want.SHA256 || read.SizeBytes != 10 || read.SignatureKey != "k.rsa.pub" ||
		read.PublishedBy != "user-1" || read.CreatedAt.IsZero() || read.State() != apkpackage.StateReady {
		t.Fatalf("read = %+v", read)
	}
	if read.Entry.Name != "tool" || len(read.Entry.Depends) != 1 || read.Entry.Depends[0] != "so:libc.musl-x86_64.so.1" || read.Entry.Description != "d" {
		t.Errorf("entry did not round-trip: %+v", read.Entry)
	}
	if read.FileName() != "tool-1.0-r0.apk" {
		t.Errorf("FileName = %q", read.FileName())
	}
	listed, err := f.store.ListListed(ctx, f.tenant, f.registry, edgeMain)
	if err != nil || len(listed) != 1 || listed[0].Name != "tool" {
		t.Fatalf("ListListed = %v, %v", names(listed), err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, edgeComm); len(l) != 0 {
		t.Errorf("another repository lists %v", names(l))
	}
	served, err := f.store.GetListedPackage(ctx, f.tenant, f.registry, edgeMain, "tool", "1.0-r0")
	if err != nil || served.ID != got.ID {
		t.Errorf("GetListedPackage = %+v, %v", served, err)
	}
	if _, err := f.store.GetListedPackage(ctx, f.tenant, f.registry, edgeComm, "tool", "1.0-r0"); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("GetListedPackage in another repository = %v, want ErrNotFound", err)
	}
	repos, err := f.store.ListRepos(ctx, f.tenant, f.registry)
	if err != nil || len(repos) != 1 || repos[0].RepoRef != edgeMain || repos[0].Generation != 1 {
		t.Errorf("ListRepos = %+v, %v", repos, err)
	}
}

func TestPublishPackage_NoRepositoryIsRefused(t *testing.T) {
	f := setup(t)
	if _, err := f.store.PublishPackage(context.Background(), f.tenant, f.registry, nil, pkg(t, "tool", "1.0-r0", "x86_64")); !errors.Is(err, apkpackage.ErrNoRepo) {
		t.Errorf("publish without a repository = %v, want ErrNoRepo", err)
	}
}

func TestPublishPackage_SamePackageInSeveralRepositoriesAndPromotion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-r0", "x86_64")
	first := publish(t, f, f.registry, p, edgeMain, v320Main)
	if first.ID == "" {
		t.Fatal("no id")
	}
	// The same content into a third repository is a promotion: one row.
	second := publish(t, f, f.registry, p, edgeComm)
	if second.ID != first.ID {
		t.Errorf("a promotion created a second row: %s != %s", second.ID, first.ID)
	}
	for _, r := range []apkpackage.RepoRef{edgeMain, v320Main, edgeComm} {
		if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, r); len(l) != 1 {
			t.Errorf("%s lists %v", r, names(l))
		}
	}
	// Already listed: refused, and the counters stay.
	before := generation(t, f, f.registry, edgeMain)
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, p); !errors.Is(err, apkpackage.ErrPackageExists) {
		t.Errorf("republishing into the same repository = %v, want ErrPackageExists", err)
	}
	// A request naming one listed and one new repository changes neither.
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMainAA, edgeMain}, p); !errors.Is(err, apkpackage.ErrPackageExists) {
		t.Errorf("partly listed = %v, want ErrPackageExists", err)
	}
	if _, err := f.store.GetRepo(ctx, f.tenant, f.registry, edgeMainAA); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("a refused publish created the repository: %v", err)
	}
	if generation(t, f, f.registry, edgeMain) != before {
		t.Error("a refused publish grew the change counter")
	}
}

func TestPublishPackage_DifferentContentIsRefusedAndArchitecturesAreSeparate(t *testing.T) {
	f := setup(t)
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	changed := pkg(t, "tool", "1.0-r0", "x86_64")
	changed.SHA256 = "different"
	if _, err := f.store.PublishPackage(context.Background(), f.tenant, f.registry, []apkpackage.RepoRef{edgeComm}, changed); !errors.Is(err, apkpackage.ErrPackageExists) {
		t.Errorf("same version, other content = %v, want ErrPackageExists", err)
	}
	// Another architecture of the same version is another package.
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "aarch64"), edgeMainAA)
	// A spelling variant of the version is the same package.
	variant := pkg(t, "tool", "01.0-r0", "x86_64")
	if _, err := f.store.PublishPackage(context.Background(), f.tenant, f.registry, []apkpackage.RepoRef{edgeComm}, variant); !errors.Is(err, apkpackage.ErrPackageExists) {
		t.Errorf("version spelling variant with other content = %v, want ErrPackageExists", err)
	}
}

func TestPublishPackage_EveryVersionStaysListed(t *testing.T) {
	f := setup(t)
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	publish(t, f, f.registry, pkg(t, "tool", "2.0-r0", "x86_64"), edgeMain)
	publish(t, f, f.registry, pkg(t, "tool", "1.5-r0", "x86_64"), edgeMain)
	l, err := f.store.ListListed(context.Background(), f.tenant, f.registry, edgeMain)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(l); len(got) != 3 || got[0] != "tool=1.0-r0@x86_64" || got[2] != "tool=2.0-r0@x86_64" {
		t.Errorf("listed = %v, want all three in version order", got)
	}
}

func TestAddToRepoAndRemoveFromRepo(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ref := apkpackage.PackageRef{Name: "tool", Version: "1.0-r0", Arch: "x86_64"}
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	before := generation(t, f, f.registry, edgeMain)

	if err := f.store.AddToRepo(ctx, f.tenant, f.registry, ref, edgeComm); err != nil {
		t.Fatalf("AddToRepo: %v", err)
	}
	if err := f.store.AddToRepo(ctx, f.tenant, f.registry, ref, edgeComm); !errors.Is(err, apkpackage.ErrPackageExists) {
		t.Errorf("AddToRepo twice = %v, want ErrPackageExists", err)
	}
	if err := f.store.AddToRepo(ctx, f.tenant, f.registry, apkpackage.PackageRef{Name: "ghost", Version: "1.0-r0", Arch: "x86_64"}, edgeComm); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("AddToRepo of an unknown package = %v, want ErrNotFound", err)
	}
	if err := f.store.AddToRepo(ctx, f.otherTenant, f.registry, ref, edgeComm); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("AddToRepo by another tenant = %v, want ErrNotFound", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, edgeComm); len(l) != 1 {
		t.Fatalf("community lists %v", names(l))
	}

	if err := f.store.RemoveFromRepo(ctx, f.tenant, f.registry, ref, edgeMain); err != nil {
		t.Fatalf("RemoveFromRepo: %v", err)
	}
	if err := f.store.RemoveFromRepo(ctx, f.tenant, f.registry, ref, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("RemoveFromRepo twice = %v, want ErrNotFound", err)
	}
	if generation(t, f, f.registry, edgeMain) != before+1 {
		t.Error("removing from a repository should grow its counter once")
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, ref); err != nil {
		t.Errorf("the package itself must stay: %v", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, edgeMain); len(l) != 0 {
		t.Errorf("main still lists %v", names(l))
	}
}

func TestPackages_AreScopedByRegistryAndTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	ref := apkpackage.PackageRef{Name: "tool", Version: "1.0-r0", Arch: "x86_64"}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.second, ref); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another registry = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.otherTenant, f.registry, ref); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another tenant = %v, want ErrNotFound", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.second, edgeMain); len(l) != 0 {
		t.Errorf("another registry lists %v", names(l))
	}
	if l, _ := f.store.ListListed(ctx, f.otherTenant, f.registry, edgeMain); len(l) != 0 {
		t.Errorf("another tenant lists %v", names(l))
	}
	// The same package in another registry is independent.
	publish(t, f, f.second, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
}

func TestPublishPackage_ConcurrentUploadsOfOnePackageCreateOneListing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var ok, exists atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", "1.0-r0", "x86_64"))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, apkpackage.ErrPackageExists):
				exists.Add(1)
			default:
				t.Errorf("publish: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || exists.Load() != 7 {
		t.Errorf("ok = %d, exists = %d, want 1 and 7", ok.Load(), exists.Load())
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, edgeMain); len(l) != 1 {
		t.Errorf("listed %v", names(l))
	}
	if g := generation(t, f, f.registry, edgeMain); g != 1 {
		t.Errorf("generation = %d, want 1", g)
	}
}

func TestPublishPackage_ConcurrentPublishesToOverlappingRepositoriesDoNotDeadlock(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			repos := []apkpackage.RepoRef{edgeMain, edgeComm, v320Main}
			if i%2 == 1 {
				repos = []apkpackage.RepoRef{v320Main, edgeComm, edgeMain}
			}
			if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, repos, pkg(t, "tool", "1."+strconv.Itoa(i)+"-r0", "x86_64")); err != nil {
				t.Errorf("publish %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if g := generation(t, f, f.registry, edgeMain); g != 10 {
		t.Errorf("generation = %d, want 10", g)
	}
}

func snap(gen int64, pending bool, tag string) apkpackage.NewSnapshot {
	return apkpackage.NewSnapshot{
		BuiltGeneration: gen, Pending: pending,
		ContentSHA256: "content-" + tag, ContentKey: "k/content-" + tag, ContentSize: 5,
	}
}

// A refresh records a snapshot of the same counter, with its blocks
// fingerprint, only while the newest snapshot is the one it was built after.
func TestSnapshots_RefreshAtTheSameGeneration(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	gen := generation(t, f, f.registry, edgeMain)
	first, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(gen, false, "a"))
	if err != nil || !first.Created {
		t.Fatalf("first = %+v, %v", first, err)
	}
	refresh := snap(gen, false, "b")
	refresh.Refresh, refresh.AfterRevision, refresh.BuiltBlocks = true, first.Snapshot.Revision, "blocks-1"
	second, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, refresh)
	if err != nil || !second.Created || second.Snapshot.Revision != 2 || second.Snapshot.BuiltGeneration != gen {
		t.Fatalf("refresh = %+v, %v", second, err)
	}
	// A concurrent refresh built after the same revision records nothing.
	again, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, refresh)
	if err != nil || again.Created {
		t.Fatalf("stale refresh = %+v, %v", again, err)
	}
	latest, err := f.store.LatestSnapshot(ctx, f.tenant, f.registry, edgeMain)
	if err != nil || latest.Revision != 2 || latest.BuiltBlocks != "blocks-1" {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
}

func TestSnapshots_ActiveReplacesActiveAndRevisionsGrow(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(0, false, "x")); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Fatalf("SaveSnapshot of an unknown repository = %v, want ErrNotFound", err)
	}
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Fatalf("ActiveSnapshot before any = %v", err)
	}
	gen := generation(t, f, f.registry, edgeMain)
	first, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(gen, false, "a"))
	if err != nil || !first.Created || first.Snapshot.Revision != 1 || first.Snapshot.State != apkpackage.SnapshotActive ||
		first.Snapshot.ActivatedAt == nil || first.Snapshot.ServedKey() != "k/content-a" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	// The same counter again records nothing.
	again, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(gen, false, "a2"))
	if err != nil || again.Created {
		t.Fatalf("same generation = %+v, %v", again, err)
	}
	publish(t, f, f.registry, pkg(t, "tool", "2.0-r0", "x86_64"), edgeMain)
	second, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), false, "b"))
	if err != nil || !second.Created || second.Snapshot.Revision != 2 {
		t.Fatalf("second = %+v, %v", second, err)
	}
	active, err := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, edgeMain)
	if err != nil || active.Revision != 2 {
		t.Fatalf("active = %+v, %v", active, err)
	}
	recent, _ := f.store.RecentSnapshots(ctx, f.tenant, f.registry, edgeMain, 10)
	if len(recent) != 2 || recent[0].State != apkpackage.SnapshotActive || recent[1].State != apkpackage.SnapshotRetired {
		t.Errorf("recent = %+v", recent)
	}
	// Another repository has its own snapshots, and another tenant sees none.
	if _, err := f.store.LatestSnapshot(ctx, f.tenant, f.registry, edgeComm); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another repository: %v", err)
	}
	if _, err := f.store.LatestSnapshot(ctx, f.otherTenant, f.registry, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another tenant: %v", err)
	}
}

func TestSnapshots_PendingFlowAndStaleActivation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	active, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), false, "a"))
	if err != nil || !active.Created {
		t.Fatal(err)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, edgeMain, 2, apkpackage.SignedIndex{}); !errors.Is(err, apkpackage.ErrNoPending) {
		t.Errorf("ActivatePending with none = %v, want ErrNoPending", err)
	}

	publish(t, f, f.registry, pkg(t, "tool", "2.0-r0", "x86_64"), edgeMain)
	p1, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), true, "p1"))
	if err != nil || !p1.Created || p1.Snapshot.State != apkpackage.SnapshotPending || p1.Snapshot.ActivatedAt != nil {
		t.Fatalf("p1 = %+v, %v", p1, err)
	}
	if a, _ := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, edgeMain); a.Revision != 1 {
		t.Errorf("a pending snapshot replaced the active one: %+v", a)
	}
	publish(t, f, f.registry, pkg(t, "tool", "3.0-r0", "x86_64"), edgeMain)
	p2, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), true, "p2"))
	if err != nil || !p2.Created {
		t.Fatal(err)
	}
	pending, err := f.store.PendingSnapshot(ctx, f.tenant, f.registry, edgeMain)
	if err != nil || pending.Revision != p2.Snapshot.Revision {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	signed := apkpackage.SignedIndex{SHA256: "signed-sha", Key: "k/signed", Size: 9, SignedBy: "fp1"}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, edgeMain, p1.Snapshot.Revision, signed); !errors.Is(err, apkpackage.ErrStalePending) {
		t.Errorf("activating the replaced snapshot = %v, want ErrStalePending", err)
	}
	got, err := f.store.ActivatePending(ctx, f.tenant, f.registry, edgeMain, p2.Snapshot.Revision, signed)
	if err != nil || got.State != apkpackage.SnapshotActive || got.SignedKey != "k/signed" || got.SignedBy != "fp1" ||
		got.SignedSize != 9 || got.ActivatedAt == nil || got.ServedKey() != "k/signed" {
		t.Fatalf("activated = %+v, %v", got, err)
	}
	if a, _ := f.store.ActiveSnapshot(ctx, f.tenant, f.registry, edgeMain); a.Revision != p2.Snapshot.Revision {
		t.Errorf("active = %+v", a)
	}
	if _, err := f.store.PendingSnapshot(ctx, f.tenant, f.registry, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("pending after activation: %v", err)
	}
	if _, err := f.store.ActivatePending(ctx, f.tenant, f.registry, edgeMain, p2.Snapshot.Revision, signed); !errors.Is(err, apkpackage.ErrNoPending) {
		t.Errorf("activating twice = %v, want ErrNoPending", err)
	}
}

func TestSnapshots_OnlyTheNewestAreKeptAndUnusedObjectsReported(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "0-r0", "x86_64"), edgeMain)
	var last apkpackage.SaveResult
	for i := 1; i <= 5; i++ {
		publish(t, f, f.registry, pkg(t, "tool", strconv.Itoa(i)+"-r0", "x86_64"), edgeMain)
		tag := strconv.Itoa(i)
		if i == 5 {
			tag = "2" // the content of the snapshot this save deletes
		}
		var err error
		last, err = f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), false, tag))
		if err != nil || !last.Created {
			t.Fatalf("save %d: %+v, %v", i, last, err)
		}
		switch i {
		case 4:
			if len(last.Obsolete) != 1 || last.Obsolete[0] != "k/content-1" {
				t.Errorf("save 4 obsolete = %v, want [k/content-1]", last.Obsolete)
			}
		default:
			if len(last.Obsolete) != 0 {
				t.Errorf("save %d reported obsolete %v", i, last.Obsolete)
			}
		}
	}
	recent, _ := f.store.RecentSnapshots(ctx, f.tenant, f.registry, edgeMain, 10)
	if len(recent) != apkpackage.KeepSnapshots || recent[0].Revision != 5 || recent[2].Revision != 3 {
		t.Fatalf("recent = %+v, want revisions 5, 4, 3", recent)
	}
	// Revisions keep growing after the oldest were deleted.
	publish(t, f, f.registry, pkg(t, "tool", "9-r0", "x86_64"), edgeMain)
	next, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(generation(t, f, f.registry, edgeMain), false, "n"))
	if err != nil || next.Snapshot.Revision != 6 {
		t.Errorf("next = %+v, %v", next, err)
	}
}

func TestSnapshots_ConcurrentBuildersRecordOneSnapshotPerGeneration(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	gen := generation(t, f, f.registry, edgeMain)
	var wg sync.WaitGroup
	var created atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(gen, false, strconv.Itoa(i)))
			if err != nil {
				t.Errorf("SaveSnapshot: %v", err)
				return
			}
			if res.Created {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Errorf("created = %d, want 1", created.Load())
	}
	if recent, _ := f.store.RecentSnapshots(ctx, f.tenant, f.registry, edgeMain, 10); len(recent) != 1 {
		t.Errorf("snapshots = %d, want 1", len(recent))
	}
}

func TestSnapshots_ConcurrentPublishesAndSnapshotsStayConsistent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "seed", "1.0-r0", "x86_64"), edgeMain)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", strconv.Itoa(i)+".0-r0", "x86_64")); err != nil {
				t.Errorf("publish: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			r, err := f.store.GetRepo(ctx, f.tenant, f.registry, edgeMain)
			if err != nil {
				t.Errorf("GetRepo: %v", err)
				return
			}
			if _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(r.Generation, false, strconv.Itoa(i))); err != nil {
				t.Errorf("SaveSnapshot: %v", err)
			}
		}()
	}
	wg.Wait()
	recent, _ := f.store.RecentSnapshots(ctx, f.tenant, f.registry, edgeMain, 20)
	seen := map[int64]bool{}
	var active int
	for i, s := range recent {
		if seen[s.BuiltGeneration] {
			t.Errorf("two snapshots built at generation %d", s.BuiltGeneration)
		}
		seen[s.BuiltGeneration] = true
		if i > 0 && s.BuiltGeneration >= recent[i-1].BuiltGeneration {
			t.Errorf("generations do not fall with the revision: %+v", recent)
		}
		if s.State == apkpackage.SnapshotActive {
			active++
		}
	}
	if active != 1 {
		t.Errorf("%d active snapshots, want 1", active)
	}
}

func TestDeleteRegistryRows_RemovesOnlyThatRegistry(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	publish(t, f, f.second, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.SaveSnapshot(ctx, f.tenant, f.registry, edgeMain, snap(1, false, "a")); err != nil {
		t.Fatal(err)
	}
	n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry)
	if err != nil || n == 0 {
		t.Fatalf("DeleteRegistryRows = %d, %v", n, err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, apkpackage.PackageRef{Name: "tool", Version: "1.0-r0", Arch: "x86_64"}); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("package survived: %v", err)
	}
	if r, _ := f.store.ListRepos(ctx, f.tenant, f.registry); len(r) != 0 {
		t.Errorf("repositories survived: %v", r)
	}
	if _, err := f.store.LatestSnapshot(ctx, f.tenant, f.registry, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("snapshot survived: %v", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.second, edgeMain); len(l) != 1 {
		t.Error("another registry was touched")
	}
	if n, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil || n != 0 {
		t.Errorf("second delete = %d, %v", n, err)
	}
}
