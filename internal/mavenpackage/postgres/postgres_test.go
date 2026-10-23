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
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// fixture is a fresh tenant with two hosted Maven registries, and the store
// over a migrated database. KURRA_TEST_DATABASE_URL unset self-skips.
type fixture struct {
	store  *mavenpackagepg.Store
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
	slug := "maven-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "")
	create := func(slug string) string {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.Maven, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return r.ID
	}
	return fixture{
		store: mavenpackagepg.New(database), tenant: tenant.ID, a: create("a"), b: create("b"),
		regs: regs, tombs: tombstonespg.New(database), db: database,
	}
}

const (
	group    = "com.acme"
	artifact = "billing"
	p1       = "token:one"
	p2       = "token:two"
)

// claimReq builds a deploy of one file of com.acme:billing.
func claimReq(version, file, digest, principal string) mavenpackage.ClaimRequest {
	key, snapshot, err := mavenpackage.ParseVersion(version)
	if err != nil {
		panic(err)
	}
	return mavenpackage.ClaimRequest{
		GroupID: group, ArtifactID: artifact, Version: version, VersionKey: key, Snapshot: snapshot,
		Principal: principal,
		File: mavenpackage.File{
			Path: "com/acme/billing/" + version + "/" + file, Kind: mavenpackage.KindContent,
			ContentDigest: digest, SHA1: "s1" + digest, MD5: "m5" + digest, SHA512: "s5" + digest, SizeBytes: 3,
		},
		LeaseTTL: time.Hour, ClaimGrace: time.Hour,
	}
}

// deploy claims and completes one file.
func (f fixture) deploy(t *testing.T, registryID string, req mavenpackage.ClaimRequest) mavenpackage.Claim {
	t.Helper()
	ctx := context.Background()
	claim, err := f.store.ClaimFile(ctx, f.tenant, registryID, req)
	if err != nil {
		t.Fatalf("ClaimFile %s: %v", req.File.Path, err)
	}
	if _, err := f.store.CompleteFile(ctx, claim, nil); err != nil {
		t.Fatalf("CompleteFile %s: %v", req.File.Path, err)
	}
	return claim
}

func (f fixture) commit(t *testing.T, registryID, principal string, versions ...string) mavenpackage.CommitResult {
	t.Helper()
	res, err := f.store.CommitVersions(context.Background(), f.tenant, registryID, group, artifact, mavenpackage.CommitRequest{Principal: principal, Versions: versions})
	if err != nil {
		t.Fatalf("CommitVersions: %v", err)
	}
	return res
}

func (f fixture) served(t *testing.T, registryID, tenant, version, file string) bool {
	t.Helper()
	v, file2, err := f.store.GetFile(context.Background(), tenant, registryID, group, artifact, version, "com/acme/billing/"+version+"/"+file)
	if errors.Is(err, mavenpackage.ErrNotFound) {
		return false
	}
	if err != nil {
		t.Fatalf("GetFile: %v", err)
	}
	return file2.Served(v)
}

// A new version is staged: complete files are not served and the version is
// not listed until a commit; the commit promotes it at once when nothing is
// pending.
func TestStore_NewVersionIsStagedUntilCommitted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "aa", p1))
	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a staged file is served")
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("ListVersions of a staged-only package: %v, want ErrNotFound", err)
	}

	if staged, err := f.store.ListStagedVersions(ctx, f.tenant, f.a, group, artifact); err != nil || len(staged) != 1 || staged[0].Version != "1.0.0" {
		t.Fatalf("ListStagedVersions = %+v, %v; want 1.0.0", staged, err)
	}
	if staged, err := f.store.ListStagedVersions(ctx, f.tenant, f.b, group, artifact); err != nil || len(staged) != 0 {
		t.Fatalf("ListStagedVersions of another registry = %+v, %v", staged, err)
	}

	res := f.commit(t, f.a, p1, "1.0.0")
	if len(res.Promoted) != 1 || res.Promoted[0] != "1.0.0" {
		t.Fatalf("commit result = %+v, want 1.0.0 promoted", res)
	}
	if staged, _ := f.store.ListStagedVersions(ctx, f.tenant, f.a, group, artifact); len(staged) != 0 {
		t.Fatalf("a committed version is still listed as staged: %+v", staged)
	}
	if !f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a committed version's file is not served")
	}
	pkg, versions, err := f.store.ListVersions(ctx, f.tenant, f.a, group, artifact)
	if err != nil || len(versions) != 1 || versions[0].State != mavenpackage.StateReady || versions[0].PublishedAt == nil {
		t.Fatalf("ListVersions = %+v, %v", versions, err)
	}
	if pkg.GroupID != group || pkg.ArtifactID != artifact || pkg.RegistryID != f.a {
		t.Fatalf("package = %+v", pkg)
	}
}

// A commit that arrives while a file is still being written waits, and the
// completion of the last file makes the version available.
func TestStore_CommitWaitsForPendingFiles(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "aa", p1))
	pending, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))
	if err != nil {
		t.Fatal(err)
	}
	res := f.commit(t, f.a, p1, "1.0.0")
	if len(res.Waiting) != 1 || len(res.Promoted) != 0 {
		t.Fatalf("commit result = %+v, want 1.0.0 waiting", res)
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.pom") {
		t.Fatal("the version is served while a file is pending")
	}

	comp, err := f.store.CompleteFile(ctx, pending, nil)
	if err != nil || !comp.Promoted {
		t.Fatalf("CompleteFile = %+v, %v; want the version promoted", comp, err)
	}
	if !f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("the version is not served after its last file completed")
	}
}

// Another principal cannot write to, or commit, a staged version while the
// lease holds; the holder's re-run replaces its own files; after the lease
// expires another principal takes the version over and its stale files go.
func TestStore_WriterLease(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "aa", p1))
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p2)); !errors.Is(err, mavenpackage.ErrLeaseHeld) {
		t.Fatalf("another principal's claim: %v, want ErrLeaseHeld", err)
	}
	if res := f.commit(t, f.a, p2, "1.0.0"); len(res.Conflicts) != 1 {
		t.Fatalf("another principal's commit = %+v, want a conflict", res)
	}

	// The holder re-runs with rebuilt bytes: its own staged file is replaced.
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "cc", p1)); err != nil {
		t.Fatalf("holder's replacement claim: %v", err)
	}

	// An expired lease is taken over, and the stale files are discarded.
	short := claimReq("1.0.0", "billing-1.0.0.jar", "dd", p1)
	short.LeaseTTL = time.Millisecond
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, short); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0-sources.jar", "ee", p2)); err != nil {
		t.Fatalf("takeover after the lease expired: %v", err)
	}
	files, err := f.store.ListFiles(ctx, f.tenant, f.a, group, artifact, "1.0.0")
	if err != nil || len(files) != 0 {
		t.Fatalf("complete files after the takeover = %+v, %v; the previous holder's must be gone", files, err)
	}
}

// A file of a version that is available never changes: identical bytes are a
// success that writes nothing, different bytes a conflict. A new path is a
// conflict too, so a released version's file set is closed.
func TestStore_PublishedFilesAreImmutable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	f.commit(t, f.a, p1, "1.0.0")

	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p2)); !errors.Is(err, mavenpackage.ErrUnchanged) {
		t.Fatalf("identical bytes: %v, want ErrUnchanged", err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1)); !errors.Is(err, mavenpackage.ErrFileExists) {
		t.Fatalf("different bytes: %v, want ErrFileExists", err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0-sources.jar", "cc", p2)); !errors.Is(err, mavenpackage.ErrFileExists) {
		t.Fatalf("new path on a ready version: %v, want ErrFileExists", err)
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0-sources.jar") {
		t.Fatal("a refused file is served")
	}

	// A signature for a file the version holds may still join; one for a file
	// it does not hold may not.
	sig := func(file, digest string) mavenpackage.ClaimRequest {
		req := claimReq("1.0.0", file, digest, p1)
		req.File.Kind = mavenpackage.KindSignature
		return req
	}
	f.deploy(t, f.a, sig("billing-1.0.0.jar.asc", "dd"))
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, sig("billing-1.0.0-sources.jar.asc", "ee")); !errors.Is(err, mavenpackage.ErrFileExists) {
		t.Fatalf("signature of an absent file: %v, want ErrFileExists", err)
	}
}

// A ready snapshot build is closed to new paths; a later build and the
// snapshot's own mutable files are not.
func TestStore_ReadySnapshotBuildIsClosed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	build := func(stamp string, n int, file, digest string) mavenpackage.ClaimRequest {
		req := claimReq("1.0-SNAPSHOT", file, digest, p1)
		req.BuildTimestamp, req.BuildNumber = stamp, n
		return req
	}
	f.deploy(t, f.a, build("20260101.100000", 1, "billing-1.0-20260101.100000-1.jar", "b1"))
	if _, err := f.store.CommitSnapshotBuild(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT", mavenpackage.SnapshotCommit{Principal: p1, Timestamp: "20260101.100000", Number: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, build("20260101.100000", 1, "billing-1.0-20260101.100000-1-sources.jar", "b2")); !errors.Is(err, mavenpackage.ErrFileExists) {
		t.Fatalf("new path on a ready build: %v, want ErrFileExists", err)
	}
	f.deploy(t, f.a, build("20260101.110000", 2, "billing-1.0-20260101.110000-2.jar", "b3"))
}

// A claim blocks the same path until it completes or goes stale; a stale claim
// is taken over by exactly one of two writers, and the loser's completion is
// refused.
func TestStore_PendingClaimsAndTakeover(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "aa", p1))
	first, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1)); !errors.Is(err, mavenpackage.ErrFilePending) {
		t.Fatalf("second claim of an unfinished path: %v, want ErrFilePending", err)
	}

	stale := claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1)
	stale.ClaimGrace = time.Millisecond
	time.Sleep(50 * time.Millisecond)
	second, err := f.store.ClaimFile(ctx, f.tenant, f.a, stale)
	if err != nil {
		t.Fatalf("takeover of a stale claim: %v", err)
	}
	if _, err := f.store.CompleteFile(ctx, first, nil); !errors.Is(err, mavenpackage.ErrClaimLost) {
		t.Fatalf("the first writer's completion after the takeover: %v, want ErrClaimLost", err)
	}
	if _, err := f.store.CompleteFile(ctx, second, nil); err != nil {
		t.Fatalf("the second writer's completion: %v", err)
	}
}

// A failed write abandons the claim and leaves nothing behind, so a retry
// works and an otherwise empty package is gone.
func TestStore_AbandonedClaimLeavesNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	claim, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	if err != nil {
		t.Fatal(err)
	}
	f.store.AbandonFile(ctx, claim)
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("package after an abandoned first deploy: %v, want ErrNotFound", err)
	}
	if _, err := f.store.CompleteFile(ctx, claim, nil); !errors.Is(err, mavenpackage.ErrClaimLost) {
		t.Fatalf("completing an abandoned claim: %v, want ErrClaimLost", err)
	}
	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
}

// Concurrent deploys of different files of one version, and of one new
// artifact, all succeed: nobody sees an unmapped unique violation.
func TestStore_ConcurrentClaims(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := claimReq("1.0.0", fmt.Sprintf("billing-1.0.0-c%d.jar", i), fmt.Sprintf("d%d", i), p1)
			claim, err := f.store.ClaimFile(ctx, f.tenant, f.a, req)
			if err == nil {
				_, err = f.store.CompleteFile(ctx, claim, nil)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent deploy failed: %v", err)
		}
	}
	files, err := f.store.ListFiles(ctx, f.tenant, f.a, group, artifact, "1.0.0")
	if err != nil || len(files) != n {
		t.Fatalf("files = %d, %v; want %d", len(files), err, n)
	}
}

// The same coordinates in two registries are independent, and another tenant's
// rows are invisible.
func TestStore_ScopedByRegistryAndTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	f.commit(t, f.a, p1, "1.0.0")
	f.deploy(t, f.b, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))

	if f.served(t, f.b, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("registry b serves a file that is still staged there")
	}
	if !f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("registry a lost its file")
	}
	if f.served(t, f.a, "00000000-0000-0000-0000-0000000000f1", "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("another tenant reads this tenant's file")
	}
	if _, err := f.store.GetPackage(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("GetPackage with another tenant's id: %v", err)
	}
}

// Removing a release turns it removed and writes a permanent tombstone, so it
// is never deployed again; a snapshot is deleted outright.
func TestStore_RemoveVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	f.commit(t, f.a, p1, "1.0.0")
	if rm, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "user", "mistake", nil); err != nil || rm.Deleted || rm.Version.State != mavenpackage.StateRemoved {
		t.Fatalf("RemoveVersion = %+v, %v", rm, err)
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a removed version is served")
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("ListVersions after removing the only version: %v", err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1)); !errors.Is(err, mavenpackage.ErrVersionRemoved) {
		t.Fatalf("redeploying a removed release: %v, want ErrVersionRemoved", err)
	}
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "user", "", nil); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("removing twice: %v, want ErrNotFound", err)
	}
	if ok, err := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "1.0.0"); err != nil || !ok {
		t.Fatalf("tombstone = %v, %v", ok, err)
	}

	// A tombstone left by another route (a purge) refuses a version that has
	// no row at all.
	if _, _, err := f.tombs.Add(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "2.0.0", tombstones.KindPurged, "test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("2.0.0", "billing-2.0.0.jar", "aa", p1)); !errors.Is(err, mavenpackage.ErrVersionRemoved) {
		t.Fatalf("deploying a tombstoned version with no row: %v", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, group, artifact); err != nil {
		t.Fatalf("the refused claim must not leave an empty package: %v", err)
	}

	f.deploy(t, f.a, claimReq("3.0-SNAPSHOT", "billing-3.0-SNAPSHOT.jar", "ss", p1))
	f.commit(t, f.a, p1, "3.0-SNAPSHOT")
	if rm, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "3.0-SNAPSHOT", "user", "", nil); err != nil || !rm.Deleted {
		t.Fatalf("RemoveVersion of a snapshot = %+v, %v", rm, err)
	}
	f.deploy(t, f.a, claimReq("3.0-SNAPSHOT", "billing-3.0-SNAPSHOT.jar", "tt", p1))
}

// Snapshot builds are committed one by one, and readers see the latest ready
// build as a unit while another is in flight.
func TestStore_SnapshotBuilds(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	build := func(stamp string, n int, file, digest string) mavenpackage.ClaimRequest {
		req := claimReq("1.0-SNAPSHOT", file, digest, p1)
		req.BuildTimestamp, req.BuildNumber = stamp, n
		return req
	}
	f.deploy(t, f.a, build("20260101.100000", 1, "billing-1.0-20260101.100000-1.jar", "b1"))
	if _, err := f.store.SnapshotInfo(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("SnapshotInfo before any build is ready: %v", err)
	}
	promoted, err := f.store.CommitSnapshotBuild(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT", mavenpackage.SnapshotCommit{Principal: p1, Timestamp: "20260101.100000", Number: 1})
	if err != nil || !promoted {
		t.Fatalf("CommitSnapshotBuild = %v, %v", promoted, err)
	}
	if !f.served(t, f.a, f.tenant, "1.0-SNAPSHOT", "billing-1.0-20260101.100000-1.jar") {
		t.Fatal("a ready build's file is not served")
	}

	// A second build is staged and invisible; the first stays the latest.
	f.deploy(t, f.a, build("20260101.110000", 2, "billing-1.0-20260101.110000-2.jar", "b2"))
	if f.served(t, f.a, f.tenant, "1.0-SNAPSHOT", "billing-1.0-20260101.110000-2.jar") {
		t.Fatal("a build in flight is served")
	}
	info, err := f.store.SnapshotInfo(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT")
	if err != nil || info.Build.Number != 1 || len(info.Files) != 1 {
		t.Fatalf("SnapshotInfo = %+v, %v; want build 1", info, err)
	}

	// A different principal cannot commit the build.
	if _, err := f.store.CommitSnapshotBuild(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT", mavenpackage.SnapshotCommit{Principal: p2, Timestamp: "20260101.110000", Number: 2}); !errors.Is(err, mavenpackage.ErrLeaseHeld) {
		t.Fatalf("another principal's build commit: %v, want ErrLeaseHeld", err)
	}
	if _, err := f.store.CommitSnapshotBuild(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT", mavenpackage.SnapshotCommit{Principal: p1, Timestamp: "20260101.110000", Number: 2}); err != nil {
		t.Fatal(err)
	}
	info, err = f.store.SnapshotInfo(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT")
	if err != nil || info.Build.Number != 2 {
		t.Fatalf("SnapshotInfo after the second build = %+v, %v; want build 2", info, err)
	}
	if _, err := f.store.CommitSnapshotBuild(ctx, f.tenant, f.a, group, artifact, "1.0-SNAPSHOT", mavenpackage.SnapshotCommit{Principal: p1, Timestamp: "20260101.120000", Number: 9}); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("committing a build with no files: %v, want ErrNotFound", err)
	}
}

// An administrator's promotion refuses a version with files still being
// written, applies the check, and returns an available version unchanged.
func TestStore_PromoteVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.pom", "aa", p1))
	pending, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PromoteVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil); !errors.Is(err, mavenpackage.ErrPendingFiles) {
		t.Fatalf("promoting with a pending file: %v", err)
	}
	if _, err := f.store.CompleteFile(ctx, pending, nil); err != nil {
		t.Fatal(err)
	}

	refuse := func(mavenpackage.Version, []mavenpackage.File) error {
		return &mavenpackage.PromotionError{Reason: "no"}
	}
	var refused *mavenpackage.PromotionError
	if _, err := f.store.PromoteVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", refuse); !errors.As(err, &refused) {
		t.Fatalf("a refusing check: %v", err)
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.pom") {
		t.Fatal("a refused promotion made the version available")
	}

	v, err := f.store.PromoteVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil)
	if err != nil || v.State != mavenpackage.StateReady {
		t.Fatalf("PromoteVersion = %+v, %v", v, err)
	}
	if v, err := f.store.PromoteVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil); err != nil || v.State != mavenpackage.StateReady {
		t.Fatalf("promoting twice = %+v, %v", v, err)
	}
	if _, err := f.store.PromoteVersion(ctx, f.tenant, f.a, group, artifact, "9.9.9", "admin", nil); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("promoting a version that does not exist: %v", err)
	}
}

// A refusing check at commit leaves the version staged and commits nothing.
func TestStore_CommitCheckRefusal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	refuse := func(mavenpackage.Version, []mavenpackage.File) error {
		return &mavenpackage.PromotionError{Reason: "needs a signature"}
	}
	_, err := f.store.CommitVersions(ctx, f.tenant, f.a, group, artifact, mavenpackage.CommitRequest{Principal: p1, Versions: []string{"1.0.0"}, Check: refuse})
	var refused *mavenpackage.PromotionError
	if !errors.As(err, &refused) {
		t.Fatalf("CommitVersions with a refusing check: %v", err)
	}
	v, err := f.store.GetVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0")
	if err != nil || v.State != mavenpackage.StateStaged || v.CommitRequestedAt != nil {
		t.Fatalf("version = %+v, %v; want staged with no commit recorded", v, err)
	}
}

// Plugin prefixes of a group are merged by prefix.
func TestStore_Plugins(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	if err := f.store.PutPlugins(ctx, f.tenant, f.a, "org.acme.plugins", []mavenpackage.Plugin{{Prefix: "foo", ArtifactID: "foo-maven-plugin", Name: "Foo"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutPlugins(ctx, f.tenant, f.a, "org.acme.plugins", []mavenpackage.Plugin{{Prefix: "bar", ArtifactID: "bar-maven-plugin"}, {Prefix: "foo", ArtifactID: "foo-maven-plugin", Name: "Foo 2"}}); err != nil {
		t.Fatal(err)
	}
	plugins, err := f.store.ListPlugins(ctx, f.tenant, f.a, "org.acme.plugins")
	if err != nil || len(plugins) != 2 || plugins[0].Prefix != "bar" || plugins[1].Name != "Foo 2" {
		t.Fatalf("plugins = %+v, %v", plugins, err)
	}
	if other, _ := f.store.ListPlugins(ctx, f.tenant, f.b, "org.acme.plugins"); len(other) != 0 {
		t.Fatalf("registry b sees registry a's plugins: %+v", other)
	}
}

// The purge hook deletes every row of a registry and no other registry's.
func TestStore_PurgeHookDeletesRegistryRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", "aa", p1))
	f.commit(t, f.a, p1, "1.0.0")
	f.deploy(t, f.b, claimReq("1.0.0", "billing-1.0.0.jar", "bb", p1))
	if err := f.store.PutPlugins(ctx, f.tenant, f.a, "org.acme.plugins", []mavenpackage.Plugin{{Prefix: "foo", ArtifactID: "foo-maven-plugin"}}); err != nil {
		t.Fatal(err)
	}

	hook := mavenpackage.NewPurgeHook(f.store)
	if hook.Ecosystem() != string(ecosystem.Maven) {
		t.Fatalf("the hook is for %q, want maven", hook.Ecosystem())
	}
	purged := registries.Registry{ID: f.a, TenantID: f.tenant, Ecosystem: ecosystem.Maven}
	if err := hook.PurgeRegistry(ctx, purged); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("package after the purge: %v", err)
	}
	if plugins, _ := f.store.ListPlugins(ctx, f.tenant, f.a, "org.acme.plugins"); len(plugins) != 0 {
		t.Fatalf("plugins after the purge: %+v", plugins)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.b, group, artifact); err != nil {
		t.Fatalf("registry b was touched: %v", err)
	}
	if err := hook.PurgeRegistry(ctx, purged); err != nil {
		t.Fatalf("a second purge: %v; it must be repeatable", err)
	}
}

// A signature file records its verification state, and a replaced file starts
// unverified again.
func TestStore_SignatureState(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	req := claimReq("1.0.0", "billing-1.0.0.jar.asc", "ss", p1)
	req.File.Kind = mavenpackage.KindSignature
	claim := f.deploy(t, f.a, req)
	if err := f.store.SetSignatureState(ctx, f.tenant, f.a, claim.FileID, mavenpackage.SigValid, "content-1"); err != nil {
		t.Fatal(err)
	}
	_, file, err := f.store.GetFile(ctx, f.tenant, f.a, group, artifact, "1.0.0", req.File.Path)
	if err != nil || file.SigState != mavenpackage.SigValid || file.SigVerifiedDigest != "content-1" {
		t.Fatalf("file = %+v, %v", file, err)
	}
	req.File.ContentDigest = "other"
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, req); err != nil {
		t.Fatal(err)
	}
	_, file, _ = f.store.GetFile(ctx, f.tenant, f.a, group, artifact, "1.0.0", req.File.Path)
	if file.SigState != mavenpackage.SigUnverified || file.SigVerifiedDigest != "" {
		t.Fatalf("a replaced signature is %q judged against %q, want unverified against nothing", file.SigState, file.SigVerifiedDigest)
	}
	if err := f.store.SetSignatureState(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, claim.FileID, mavenpackage.SigValid, "content-1"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("another tenant sets a state: %v", err)
	}
}

// Replacing a content file moves the verdict on its signature in the same
// transaction as its digest, so the signature never vouches for bytes it was
// not verified against; and a verdict reached against a signature that has
// been replaced since is not applied.
func TestStore_ContentClaimAppliesTheSignatureVerdict(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const base = "com/acme/billing/1.0.0/"
	const jar, asc = base + "billing-1.0.0.jar", base + "billing-1.0.0.jar.asc"

	sigReq := claimReq("1.0.0", "billing-1.0.0.jar.asc", "sig-1", p1)
	sigReq.File.Kind = mavenpackage.KindSignature
	sigReq.File.SigState, sigReq.File.SigVerifiedDigest = mavenpackage.SigValid, "jar-1"
	f.deploy(t, f.a, sigReq)
	jarReq := claimReq("1.0.0", "billing-1.0.0.jar", "jar-1", p1)
	f.deploy(t, f.a, jarReq)

	state := func() (string, string) {
		t.Helper()
		_, file, err := f.store.GetFile(ctx, f.tenant, f.a, group, artifact, "1.0.0", asc)
		if err != nil {
			t.Fatal(err)
		}
		return file.SigState, file.SigVerifiedDigest
	}
	if s, d := state(); s != mavenpackage.SigValid || d != "jar-1" {
		t.Fatalf("before the replacement: %s against %q", s, d)
	}

	// The content is rebuilt; the new bytes do not verify against sig-1.
	jarReq.File.ContentDigest = "jar-2"
	jarReq.Signature = &mavenpackage.SignatureVerdict{Path: asc, SignatureDigest: "sig-1", State: mavenpackage.SigInvalid}
	f.deploy(t, f.a, jarReq)
	if s, d := state(); s != mavenpackage.SigInvalid || d != "jar-2" {
		t.Fatalf("after the replacement: %s against %q, want invalid against jar-2", s, d)
	}

	// A verdict about a signature that is no longer the stored one is dropped.
	jarReq.File.ContentDigest = "jar-3"
	jarReq.Signature = &mavenpackage.SignatureVerdict{Path: asc, SignatureDigest: "some-other-sig", State: mavenpackage.SigValid}
	f.deploy(t, f.a, jarReq)
	if s, d := state(); s != mavenpackage.SigInvalid || d != "jar-2" {
		t.Fatalf("a verdict on another signature changed it: %s against %q", s, d)
	}
}
