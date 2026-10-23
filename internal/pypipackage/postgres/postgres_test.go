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
	"github.com/kurra-dev/kurra/internal/pypipackage"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

type env struct {
	database *bun.DB
	store    *pypipackagepg.Store
	regs     *registriespg.Store
	org      *orgpg.Store
	ten      *tenancypg.Store
	tomb     *tombstonespg.Store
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
		database: database,
		store:    pypipackagepg.New(database),
		regs:     registriespg.New(database, ""),
		org:      orgpg.New(database),
		ten:      tenancypg.New(database, rbacpg.New(database)),
		tomb:     tombstonespg.New(database),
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
	tenant, err := e.ten.CreateTenant(ctx, organization.ID, "Acme", uniq("pypi-pkg"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tenant.ID
}

func (e env) hostedRegistry(t *testing.T, tenantID string) string {
	t.Helper()
	slug := uniq("hosted")
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
	})
	if err != nil {
		t.Fatalf("create hosted registry: %v", err)
	}
	return r.ID
}

// testFile is a sdist upload of version (its canonical form is the
// version itself for the plain versions these tests use).
func testFile(version, filename, sha string) pypipackage.File {
	key, err := tombstones.CanonicalVersion(ecosystem.PyPI, version)
	if err != nil {
		panic(err)
	}
	return pypipackage.File{
		Version: version, CanonicalVersion: key, Filename: filename, FileType: pypipackage.FileTypeSdist,
		PyVersion: "source", Metadata: map[string]any{"summary": []string{"a package"}},
		SHA256: sha, MD5: "m" + sha, Blake2b256: "b" + sha, SizeBytes: 3, UploadedBy: "user-1",
	}
}

func testWheel(version, filename, sha string) pypipackage.File {
	f := testFile(version, filename, sha)
	f.FileType, f.PyVersion = pypipackage.FileTypeWheel, "py3"
	f.HasMetadata, f.MetadataSHA256, f.RequiresPython = true, "meta"+sha, ">=3.8"
	return f
}

var noop = func(context.Context) error { return nil }

// A file round-trips with every column, in a project, release and file row
// scoped to the registry.
func TestStore_PutFile_RoundTrip(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	f := testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "aaa")
	f.UploadTime = time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	pkg, saved, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "Demo", f, noop)
	if err != nil {
		t.Fatalf("PutFile: %v", err)
	}
	if pkg.TenantID != tenantID || pkg.RegistryID != registryID || pkg.NormalizedName != "demo" || pkg.DisplayName != "Demo" {
		t.Fatalf("package = %+v", pkg)
	}
	if saved.State != pypipackage.StateReady || saved.PendingSince != nil || saved.CanonicalVersion != f.CanonicalVersion {
		t.Fatalf("saved = %+v, want a ready file with no pending claim", saved)
	}

	got, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py3-none-any.whl")
	if err != nil {
		t.Fatalf("GetFile: %v", err)
	}
	if got.SHA256 != "aaa" || got.MD5 != "maaa" || got.Blake2b256 != "baaa" || got.SizeBytes != 3 || got.RequiresPython != ">=3.8" ||
		!got.HasMetadata || got.MetadataSHA256 != "metaaaa" || got.UploadedBy != "user-1" || got.FileType != pypipackage.FileTypeWheel ||
		got.PyVersion != "py3" || got.Yanked || got.State != pypipackage.StateReady || got.CanonicalVersion != f.CanonicalVersion ||
		got.Version != "1.0.0" || got.ReleaseID == "" {
		t.Fatalf("GetFile = %+v", got)
	}
	if !got.UploadTime.Equal(f.UploadTime) {
		t.Fatalf("UploadTime = %v, want %v", got.UploadTime, f.UploadTime)
	}
	if v, _ := got.Metadata["summary"].([]any); len(v) != 1 || v[0] != "a package" {
		t.Fatalf("Metadata = %v, want the form fields", got.Metadata)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if err != nil || len(files) != 1 || files[0].Filename != got.Filename {
		t.Fatalf("ListFiles = %v, %v", files, err)
	}
}

// Every call is scoped to (tenant, registry): the same project name in two
// registries is two projects, and another tenant, or another tenant's
// registry id, finds nothing.
func TestStore_ScopedToTenantAndRegistry(t *testing.T) {
	e := setup(t)
	tenantA, tenantB := e.tenant(t), e.tenant(t)
	regA1, regA2, regB := e.hostedRegistry(t, tenantA), e.hostedRegistry(t, tenantA), e.hostedRegistry(t, tenantB)
	ctx := context.Background()

	for registryID, sha := range map[string]string{regA1: "a1", regA2: "a2"} {
		if _, _, err := e.store.PutFile(ctx, tenantA, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", sha), noop); err != nil {
			t.Fatalf("PutFile in %s: %v", registryID, err)
		}
	}
	for registryID, sha := range map[string]string{regA1: "a1", regA2: "a2"} {
		f, err := e.store.GetFile(ctx, tenantA, registryID, "demo", "demo-1.0.0.tar.gz")
		if err != nil || f.SHA256 != sha {
			t.Fatalf("GetFile in %s = %+v, %v, want sha %s", registryID, f, err, sha)
		}
	}

	// Tenant B looking at tenant A's registry, and the other way around.
	for _, c := range []struct{ tenant, registry string }{{tenantB, regA1}, {tenantA, regB}} {
		if _, err := e.store.GetPackage(ctx, c.tenant, c.registry, "demo"); !errors.Is(err, pypipackage.ErrNotFound) {
			t.Fatalf("GetPackage(%s, %s) err = %v, want ErrNotFound", c.tenant, c.registry, err)
		}
		if _, err := e.store.ListFiles(ctx, c.tenant, c.registry, "demo"); !errors.Is(err, pypipackage.ErrNotFound) {
			t.Fatalf("ListFiles(%s, %s) err = %v, want ErrNotFound", c.tenant, c.registry, err)
		}
		if _, err := e.store.GetFile(ctx, c.tenant, c.registry, "demo", "demo-1.0.0.tar.gz"); !errors.Is(err, pypipackage.ErrNotFound) {
			t.Fatalf("GetFile(%s, %s) err = %v, want ErrNotFound", c.tenant, c.registry, err)
		}
		if _, err := e.store.RemoveRelease(ctx, c.tenant, c.registry, "demo", "1.0.0", "x", ""); !errors.Is(err, pypipackage.ErrNotFound) {
			t.Fatalf("RemoveRelease(%s, %s) err = %v, want ErrNotFound", c.tenant, c.registry, err)
		}
	}
	// And the removal in the right registry leaves the other one alone.
	if n, err := e.store.RemoveRelease(ctx, tenantA, regA1, "demo", "1.0.0", "u", "r"); err != nil || n != 1 {
		t.Fatalf("RemoveRelease = %d, %v, want 1 file", n, err)
	}
	if _, err := e.store.GetFile(ctx, tenantA, regA2, "demo", "demo-1.0.0.tar.gz"); err != nil {
		t.Fatalf("file of the other registry after the removal: %v", err)
	}
}

// The duplicate answers of the claim step.
func TestStore_PutFile_DuplicateAnswers(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	put := func(f pypipackage.File, fn func(context.Context) error) (pypipackage.File, error) {
		_, saved, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", f, fn)
		return saved, err
	}
	if _, err := put(testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
		t.Fatal(err)
	}
	called := false
	mustNotRun := func(context.Context) error { called = true; return nil }

	if existing, err := put(testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), mustNotRun); !errors.Is(err, pypipackage.ErrFileIdentical) || existing.SHA256 != "aaa" {
		t.Fatalf("identical: err = %v, existing = %+v, want ErrFileIdentical with the existing file", err, existing)
	}
	if existing, err := put(testFile("1.0.0", "demo-1.0.0.tar.gz", "bbb"), mustNotRun); !errors.Is(err, pypipackage.ErrFileExists) || existing.SHA256 != "aaa" {
		t.Fatalf("different bytes: err = %v, existing = %+v, want ErrFileExists", err, existing)
	}
	// A second sdist of the release; another spelling of the version is the
	// same release.
	if _, err := put(testFile("1.0.0", "demo-1.0.0.zip", "ccc"), mustNotRun); !errors.Is(err, pypipackage.ErrSdistExists) {
		t.Fatalf("second sdist: err = %v, want ErrSdistExists", err)
	}
	other := testFile("1.0", "demo-1.0.tar.gz", "ddd")
	if _, err := put(other, mustNotRun); !errors.Is(err, pypipackage.ErrSdistExists) {
		t.Fatalf("second sdist, other spelling: err = %v, want ErrSdistExists", err)
	}
	// A wheel next to the sdist is fine.
	if _, err := put(testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "eee"), noop); err != nil {
		t.Fatalf("wheel: %v", err)
	}
	if called {
		t.Fatal("store ran for an upload the claim step refused")
	}
}

// A pending claim answers ErrFilePending to a second upload of the same file
// while the first writes its content outside any transaction, and nothing is
// visible until the first finishes.
func TestStore_PutFile_PendingClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	writing, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), func(context.Context) error {
			close(writing)
			<-release
			return nil
		})
		done <- err
	}()
	<-writing

	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); !errors.Is(err, pypipackage.ErrFilePending) {
		t.Fatalf("second upload during the write: err = %v, want ErrFilePending", err)
	}
	// While the claim is held, other files of the project upload freely
	// (no transaction is held across the write).
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), noop); err != nil {
		t.Fatalf("another file during the write: %v", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetFile of a pending file: err = %v, want ErrNotFound", err)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if err != nil || len(files) != 1 {
		t.Fatalf("ListFiles during the write = %d files, %v, want only the finished wheel", len(files), err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first upload: %v", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); err != nil {
		t.Fatalf("GetFile after the upload finished: %v", err)
	}
}

// A failed write releases the claim and leaves no rows, so the upload can be
// retried.
func TestStore_PutFile_FailedWriteReleasesClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("err = %v, want %v", err, errWrite)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "demo"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetPackage after a failed first upload: err = %v, want ErrNotFound (the name is not owned)", err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
		t.Fatalf("retry: %v", err)
	}

	// A failed second file of an existing release leaves the first.
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("err = %v, want %v", err, errWrite)
	}
	if files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo"); err != nil || len(files) != 1 {
		t.Fatalf("ListFiles = %d files, %v, want the first file", len(files), err)
	}
}

// Removal is a soft delete under the release lock: the files leave reads, a
// tombstone is written, the filename and the version are never reused, and
// the project row stays.
func TestStore_RemoveRelease(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), noop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "ccc"), noop); err != nil {
		t.Fatal(err)
	}

	// Another spelling of the version removes the same release.
	n, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0", "user-9", "bad release")
	if err != nil || n != 2 {
		t.Fatalf("RemoveRelease = %d, %v, want 2 files", n, err)
	}
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "u", ""); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("second RemoveRelease err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetFile of a removed file: err = %v, want ErrNotFound", err)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if err != nil || len(files) != 1 || files[0].Filename != "demo-2.0.0.tar.gz" {
		t.Fatalf("ListFiles = %+v, %v, want only version 2.0.0", files, err)
	}

	if ok, err := e.tomb.IsTombstoned(ctx, tenantID, registryID, ecosystem.PyPI, "demo", "1.0.0"); err != nil || !ok {
		t.Fatalf("IsTombstoned = %v, %v, want true", ok, err)
	}
	// Removed filename, new file of the removed release, another spelling of
	// the version.
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "zzz"), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
		t.Fatalf("removed filename: err = %v, want ErrFileRemoved", err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-cp311-cp311-any.whl", "zzz"), noop); !errors.Is(err, pypipackage.ErrReleaseRemoved) {
		t.Fatalf("new file of a removed release: err = %v, want ErrReleaseRemoved", err)
	}
	other := testFile("1.0", "demo-1.0.zip", "zzz")
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", other, noop); !errors.Is(err, pypipackage.ErrReleaseRemoved) {
		t.Fatalf("other spelling of a removed version: err = %v, want ErrReleaseRemoved", err)
	}
	// The project row stays, so the name stays with the registry.
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "demo"); err != nil {
		t.Fatalf("GetPackage after removal: %v", err)
	}
	// Removing everything leaves a project with no files (an empty index).
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "2.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo"); err != nil || len(files) != 0 {
		t.Fatalf("ListFiles of an all-removed project = %d files, %v, want none and no error", len(files), err)
	}
}

// Every write bumps the project's revision (so the index ETag changes), and a
// write that changes nothing does not.
func TestStore_RevisionBumpsOnEveryWrite(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	revision := func() int64 {
		t.Helper()
		pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return pkg.Revision
	}
	step := func(name string, write func(), wantChange bool) {
		t.Helper()
		before := revision()
		write()
		if changed := revision() != before; changed != wantChange {
			t.Fatalf("%s: revision changed = %v (%d -> %d), want %v", name, changed, before, revision(), wantChange)
		}
	}

	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
		t.Fatal(err)
	}
	if revision() < 2 {
		t.Fatalf("revision = %d after the first upload, want it bumped past the initial 1", revision())
	}
	step("second file", func() {
		if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), noop); err != nil {
			t.Fatal(err)
		}
	}, true)
	step("identical re-upload", func() {
		_, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop)
		if !errors.Is(err, pypipackage.ErrFileIdentical) {
			t.Fatalf("err = %v, want ErrFileIdentical", err)
		}
	}, false)
	step("failed upload", func() {
		boom := errors.New("storage down")
		if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "ccc"), func(context.Context) error { return boom }); !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	}, false)
	step("yank", func() {
		if _, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1", true, "r", "u"); err != nil || !changed {
			t.Fatalf("SetYanked = %v, %v", changed, err)
		}
	}, true)
	step("yank again, same reason", func() {
		if _, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", true, "r", "u"); err != nil || changed {
			t.Fatalf("SetYanked = %v, %v, want no change", changed, err)
		}
	}, false)
	step("yank reason change", func() {
		if _, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", true, "r2", "u"); err != nil || !changed {
			t.Fatalf("SetYanked = %v, %v", changed, err)
		}
	}, true)
	step("unyank", func() {
		if _, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", false, "", "u"); err != nil || !changed {
			t.Fatalf("SetYanked = %v, %v", changed, err)
		}
	}, true)
	step("unyank again", func() {
		if _, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", false, "", "u"); err != nil || changed {
			t.Fatalf("SetYanked = %v, %v, want no change", changed, err)
		}
	}, false)
	step("removal", func() {
		if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "u", ""); err != nil {
			t.Fatal(err)
		}
	}, true)
}

// Yank is a flag on the release: it shows on every file read (including a
// file added later), clears on unyank, is scoped to one registry of one
// tenant, and leaves the release active (nothing tombstoned).
func TestStore_SetYanked(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	otherRegistry := e.hostedRegistry(t, tenantID)
	otherTenant := e.tenant(t)
	ctx := context.Background()

	for _, reg := range []string{registryID, otherRegistry} {
		if _, _, err := e.store.PutFile(ctx, tenantID, reg, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
			t.Fatal(err)
		}
	}
	rel, changed, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "v1.0", true, "security issue", "user-7")
	if err != nil || !changed || !rel.Yanked || rel.YankedReason != "security issue" || rel.YankedBy != "user-7" || rel.YankedAt == nil || rel.State != pypipackage.ReleaseActive || rel.Version != "1.0.0" {
		t.Fatalf("SetYanked = %+v, %v, %v", rel, changed, err)
	}

	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), noop); err != nil {
		t.Fatalf("a yanked release takes another file: %v", err)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if err != nil || len(files) != 2 {
		t.Fatalf("ListFiles = %+v, %v", files, err)
	}
	for _, f := range files {
		if !f.Yanked || f.YankedReason != "security issue" {
			t.Fatalf("file %s = yanked %v %q, want the release's flag", f.Filename, f.Yanked, f.YankedReason)
		}
	}
	got, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz")
	if err != nil || !got.Yanked || got.YankedReason != "security issue" {
		t.Fatalf("GetFile = %+v, %v, want the yank flag", got, err)
	}
	if ok, err := e.tomb.IsTombstoned(ctx, tenantID, registryID, ecosystem.PyPI, "demo", "1.0.0"); err != nil || ok {
		t.Fatalf("IsTombstoned = %v, %v: a yank is not a removal", ok, err)
	}

	// The same project in another registry of the tenant is untouched.
	other, err := e.store.ListFiles(ctx, tenantID, otherRegistry, "demo")
	if err != nil || len(other) != 1 || other[0].Yanked {
		t.Fatalf("other registry = %+v, %v, want no yank", other, err)
	}
	// Another tenant cannot reach the release.
	if _, _, err := e.store.SetYanked(ctx, otherTenant, registryID, "demo", "1.0.0", true, "", "u"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("another tenant: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "3.0.0", true, "", "u"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("unknown release: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "garbage", true, "", "u"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("invalid version: err = %v, want ErrNotFound", err)
	}

	rel, changed, err = e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", false, "ignored", "user-7")
	if err != nil || !changed || rel.Yanked || rel.YankedReason != "" || rel.YankedAt != nil {
		t.Fatalf("unyank = %+v, %v, %v", rel, changed, err)
	}
	if got, _ := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); got.Yanked {
		t.Fatalf("file still yanked after unyank: %+v", got)
	}

	// A removed release cannot be yanked.
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, "demo", "1.0.0", true, "", "u"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("removed release: err = %v, want ErrNotFound", err)
	}
}

// ListPackages lists the registry's projects by name, including one whose
// releases were all removed, and no other registry's or tenant's.
func TestStore_ListPackages(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	otherRegistry := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, name := range []string{"zeta", "alpha", "mid"} {
		if _, _, err := e.store.PutFile(ctx, tenantID, registryID, name, name, testFile("1.0.0", name+"-1.0.0.tar.gz", "s"+name), noop); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, otherRegistry, "elsewhere", "elsewhere", testFile("1.0.0", "elsewhere-1.0.0.tar.gz", "sx"), noop); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "mid", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}

	pkgs, err := e.store.ListPackages(ctx, tenantID, registryID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range pkgs {
		names = append(names, p.NormalizedName)
	}
	if len(names) != 3 || names[0] != "alpha" || names[1] != "mid" || names[2] != "zeta" {
		t.Fatalf("names = %v, want [alpha mid zeta]", names)
	}
	if pkgs, err := e.store.ListPackages(ctx, e.tenant(t), registryID); err != nil || len(pkgs) != 0 {
		t.Fatalf("another tenant sees %d projects, %v", len(pkgs), err)
	}
}

// A file keeps the digest of the attestations its upload carried.
func TestStore_ProvenanceDigestRoundTrips(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	f := testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa")
	f.ProvenanceSHA256 = "prov-digest"
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", f, noop); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz")
	if err != nil || got.ProvenanceSHA256 != "prov-digest" {
		t.Fatalf("GetFile = %+v, %v, want the provenance digest", got, err)
	}
	if plain, _ := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); plain.ProvenanceKey(registryID) == "" {
		t.Fatal("ProvenanceKey is empty")
	}
}

// A release removed while a file of it is being written is not published
// behind the removal: the upload fails and the file never becomes ready.
func TestStore_PutFile_ReleaseRemovedMidUpload(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "aaa"), noop); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), func(ctx context.Context) error {
		_, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", "")
		return err
	})
	if !errors.Is(err, pypipackage.ErrReleaseRemoved) {
		t.Fatalf("err = %v, want ErrReleaseRemoved", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py3-none-any.whl"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetFile of the raced file: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "bbb"), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
		t.Fatalf("retry of the raced filename: err = %v, want ErrFileRemoved", err)
	}
}

// Releases are keyed by canonical version: spellings of one version share a
// release, so two sdists cannot slip in under "1.0" and "1.0.0".
func TestStore_ConcurrentUploadsOfOneFile_ExactlyOneClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	const n = 10

	var mu sync.Mutex
	results := map[string]int{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := e.store.PutFile(ctx, tenantID, registryID, "race", "race", testFile("1.0.0", "race-1.0.0.tar.gz", "sha"+strconv.Itoa(i)), func(context.Context) error {
				time.Sleep(20 * time.Millisecond)
				return nil
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				results["ok"]++
			case errors.Is(err, pypipackage.ErrFilePending):
				results["pending"]++
			case errors.Is(err, pypipackage.ErrFileExists):
				results["exists"]++
			default:
				t.Errorf("uploader %d: unexpected err = %v", i, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if results["ok"] != 1 || results["ok"]+results["pending"]+results["exists"] != n {
		t.Fatalf("results = %v, want exactly one winner and the rest pending or exists", results)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "race")
	if err != nil || len(files) != 1 {
		t.Fatalf("ListFiles = %d files, %v, want 1", len(files), err)
	}
}

// Deleting a registry's rows removes every project of it, and only its own.
func TestStore_DeleteRegistryRows(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	reg1, reg2 := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, registryID := range []string{reg1, reg2} {
		for _, name := range []string{"one", "two"} {
			if _, _, err := e.store.PutFile(ctx, tenantID, registryID, name, name, testFile("1.0.0", name+"-1.0.0.tar.gz", "sha"+name), noop); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n, err := e.store.DeleteRegistryRows(ctx, tenantID, reg1); err != nil || n != 2 {
		t.Fatalf("DeleteRegistryRows = %d, %v, want 2", n, err)
	}
	if n, err := e.store.DeleteRegistryRows(ctx, tenantID, reg1); err != nil || n != 0 {
		t.Fatalf("second DeleteRegistryRows = %d, %v, want 0 (idempotent)", n, err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, reg1, "one"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetPackage in the purged registry: err = %v", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, reg2, "two", "two-1.0.0.tar.gz"); err != nil {
		t.Fatalf("GetFile in the other registry: %v", err)
	}
}

// The canonical key the tests above rely on: spellings of one version agree.
func TestCanonicalVersionKeysAgree(t *testing.T) {
	a, _ := tombstones.CanonicalVersion(ecosystem.PyPI, "1.0")
	b, _ := tombstones.CanonicalVersion(ecosystem.PyPI, "1.0.0")
	c, _ := tombstones.CanonicalVersion(ecosystem.PyPI, "v1.0.0.0")
	if a == "" || a != b || b != c {
		t.Fatalf("keys = %q, %q, %q, want one non-empty key", a, b, c)
	}
}
