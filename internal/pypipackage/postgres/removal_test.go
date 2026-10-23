package postgres_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// recorder collects the object keys a purge or reap asks to delete.
type recorder struct {
	mu   sync.Mutex
	keys []string
}

func (r *recorder) delete(_ context.Context, keys []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = append(r.keys, keys...)
	return nil
}

func (r *recorder) has(registryID, sha string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.keys, pypipackage.BlobKey(registryID, sha))
}

func (e env) put(t *testing.T, tenantID, registryID, name string, f pypipackage.File) {
	t.Helper()
	if _, _, err := e.store.PutFile(context.Background(), tenantID, registryID, name, name, f, noop); err != nil {
		t.Fatalf("PutFile %s: %v", f.Filename, err)
	}
}

func (e env) tombstoned(t *testing.T, tenantID, registryID, name, version string) bool {
	t.Helper()
	ok, err := e.tomb.IsTombstoned(context.Background(), tenantID, registryID, ecosystem.PyPI, name, version)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// age moves a project's removals back in time, to pass the retention cutoff.
func (e env) age(t *testing.T, tenantID, registryID, name string, d time.Duration) {
	t.Helper()
	pkg, err := e.store.GetPackage(context.Background(), tenantID, registryID, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"pypi_releases", "pypi_package_files"} {
		_, err := e.database.NewRaw("UPDATE "+table+" SET removed_at = removed_at - make_interval(secs => ?) WHERE package_id = ? AND removed_at IS NOT NULL",
			d.Seconds(), pkg.ID).Exec(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Removing a file hides it at once, keeps the release and its other files,
// bumps the revision and records the filename for good.
func TestStore_RemoveFile(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "sdist"))
	e.put(t, tenantID, registryID, "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "wheel"))
	before, _ := e.store.GetPackage(ctx, tenantID, registryID, "demo")

	f, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py3-none-any.whl", "admin")
	if err != nil || f.State != pypipackage.StateRemoved || f.RemovedBy != "admin" || f.RemovedAt == nil {
		t.Fatalf("RemoveFile = %+v, %v", f, err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", f.Filename); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetFile of the removed file: err = %v, want ErrNotFound", err)
	}
	files, err := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if err != nil || len(files) != 1 || files[0].Filename != "demo-1.0.0.tar.gz" {
		t.Fatalf("ListFiles = %v, %v, want only the sdist", files, err)
	}
	if after, _ := e.store.GetPackage(ctx, tenantID, registryID, "demo"); after.Revision <= before.Revision {
		t.Fatalf("revision %d -> %d, want a bump", before.Revision, after.Revision)
	}
	if e.tombstoned(t, tenantID, registryID, "demo", "1.0.0") {
		t.Fatal("removing a file tombstoned the version")
	}
	// The release stays usable; the filename never is, with the same bytes or others.
	for _, sha := range []string{"wheel", "other"} {
		if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", f.Filename, sha), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
			t.Fatalf("re-upload of the removed filename (sha %s): err = %v, want ErrFileRemoved", sha, err)
		}
	}
	e.put(t, tenantID, registryID, "demo", testWheel("1.0.0", "demo-1.0.0-py2-none-any.whl", "wheel2"))

	// A second removal, or one of a file that never existed, finds nothing.
	for _, name := range []string{f.Filename, "demo-9.9.9.tar.gz"} {
		if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", name, "admin"); !errors.Is(err, pypipackage.ErrNotFound) {
			t.Fatalf("RemoveFile(%s): err = %v, want ErrNotFound", name, err)
		}
	}
	// Another tenant's registry id finds nothing.
	other := e.tenant(t)
	if _, err := e.store.RemoveFile(ctx, other, registryID, "demo", "demo-1.0.0.tar.gz", "x"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("RemoveFile under another tenant: err = %v, want ErrNotFound", err)
	}
}

// Removing a project removes every active release in one go and keeps the
// project row, so the name stays the registry's.
func TestStore_RemovePackage(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "a"))
	e.put(t, tenantID, registryID, "demo", testFile("2.0", "demo-2.0.tar.gz", "b"))
	e.put(t, tenantID, registryID, "demo", testWheel("2.0", "demo-2.0-py3-none-any.whl", "c"))
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	rels, files, err := e.store.RemovePackage(ctx, tenantID, registryID, "demo", "admin", "cleanup")
	if err != nil || len(rels) != 1 || rels[0].Version != "2.0" || files != 2 {
		t.Fatalf("RemovePackage = %v, %d, %v, want the 2.0 release and 2 files", rels, files, err)
	}
	if got, err := e.store.ListFiles(ctx, tenantID, registryID, "demo"); err != nil || len(got) != 0 {
		t.Fatalf("ListFiles after = %v, %v, want an existing project with no files", got, err)
	}
	for _, v := range []string{"1.0.0", "2.0.0", "2"} {
		if !e.tombstoned(t, tenantID, registryID, "demo", v) {
			t.Fatalf("version %s is not tombstoned", v)
		}
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "demo", "admin", ""); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	// A new version of the same project uploads.
	e.put(t, tenantID, registryID, "demo", testFile("3.0.0", "demo-3.0.0.tar.gz", "d"))
}

// Restore returns a release inside the retention window with the files its
// removal took, clears its tombstone, and refuses after the window, after a
// purge, and for a release that is not removed.
func TestStore_RestoreRelease(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	cutoff := registries.RestoreCutoff(30, time.Now())

	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "sdist"))
	e.put(t, tenantID, registryID, "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "wheel"))
	e.put(t, tenantID, registryID, "demo", testWheel("1.0.0", "demo-1.0.0-py2-none-any.whl", "wheel2"))
	// One file went on its own before the release did: it stays removed.
	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py2-none-any.whl", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "1.0.0", cutoff); !errors.Is(err, pypipackage.ErrNotRemoved) {
		t.Fatalf("restore of an active release: err = %v, want ErrNotRemoved", err)
	}
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1", "admin", "bad"); err != nil {
		t.Fatal(err)
	}
	before, _ := e.store.GetPackage(ctx, tenantID, registryID, "demo")

	rel, n, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "v1.0", cutoff)
	if err != nil || rel.State != pypipackage.ReleaseActive || rel.RemovedAt != nil || n != 2 {
		t.Fatalf("RestoreRelease = %+v, %d, %v, want an active release and 2 files", rel, n, err)
	}
	files, _ := e.store.ListFiles(ctx, tenantID, registryID, "demo")
	if len(files) != 2 {
		t.Fatalf("ListFiles = %d files, want the sdist and one wheel (the file removed on its own stays removed)", len(files))
	}
	if e.tombstoned(t, tenantID, registryID, "demo", "1.0.0") {
		t.Fatal("the removal tombstone survived the restore")
	}
	if after, _ := e.store.GetPackage(ctx, tenantID, registryID, "demo"); after.Revision <= before.Revision {
		t.Fatal("restore did not bump the revision")
	}
	// The removed file still cannot be uploaded again.
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testWheel("1.0.0", "demo-1.0.0-py2-none-any.whl", "wheel2"), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
		t.Fatalf("re-upload of the file removed on its own: err = %v, want ErrFileRemoved", err)
	}

	// Outside the retention window.
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	e.age(t, tenantID, registryID, "demo", 31*24*time.Hour)
	if _, _, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "1.0.0", cutoff); !errors.Is(err, pypipackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: err = %v, want ErrRetentionEnded", err)
	}
	if !e.tombstoned(t, tenantID, registryID, "demo", "1.0.0") {
		t.Fatal("a refused restore cleared the tombstone")
	}

	// After a purge.
	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "1.0.0", time.Time{}); !errors.Is(err, pypipackage.ErrPurged) {
		t.Fatalf("restore after purge: err = %v, want ErrPurged", err)
	}
	if _, _, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "9.9.9", cutoff); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("restore of an unknown release: err = %v, want ErrNotFound", err)
	}
}

// A file removed on its own restores inside the window; one removed with its
// release restores through the release; a purged one never does.
func TestStore_RestoreFile(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	cutoff := registries.RestoreCutoff(30, time.Now())

	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "sdist"))
	e.put(t, tenantID, registryID, "demo", testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "wheel"))
	if _, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", cutoff); !errors.Is(err, pypipackage.ErrNotRemoved) {
		t.Fatalf("restore of a ready file: err = %v, want ErrNotRemoved", err)
	}

	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin"); err != nil {
		t.Fatal(err)
	}
	// Another sdist takes the release's place: the old one cannot come back.
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.zip", "zip"))
	if _, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", cutoff); !errors.Is(err, pypipackage.ErrSdistExists) {
		t.Fatalf("restore next to another sdist: err = %v, want ErrSdistExists", err)
	}
	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.zip", "admin"); err != nil {
		t.Fatal(err)
	}
	f, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", cutoff)
	if err != nil || f.State != pypipackage.StateReady || f.RemovedAt != nil {
		t.Fatalf("RestoreFile = %+v, %v", f, err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", f.Filename); err != nil {
		t.Fatalf("GetFile after the restore: %v", err)
	}

	// Outside the window, and a file of a removed release.
	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py3-none-any.whl", "admin"); err != nil {
		t.Fatal(err)
	}
	e.age(t, tenantID, registryID, "demo", 31*24*time.Hour)
	if _, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0-py3-none-any.whl", cutoff); !errors.Is(err, pypipackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: err = %v, want ErrRetentionEnded", err)
	}
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", cutoff); !errors.Is(err, pypipackage.ErrReleaseNotActive) {
		t.Fatalf("restore of a file of a removed release: err = %v, want ErrReleaseNotActive", err)
	}
	if _, err := e.store.PurgeFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.RestoreFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", cutoff); !errors.Is(err, pypipackage.ErrPurged) {
		t.Fatalf("restore after purge: err = %v, want ErrPurged", err)
	}
}

// Purge keeps the permanent tombstone and deletes only objects no other file
// references: two files with the same bytes share one object, which survives
// until the last of them is purged. A repeated purge repeats the delete.
func TestStore_PurgeKeepsTombstoneAndSharedBlobs(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	// 1.0.0 and 2.0.0 share the sdist's bytes ("shared"); each wheel has its
	// own, and wheel 1 carries provenance that 2.0.0's wheel does not.
	w1 := testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "w1")
	w1.ProvenanceSHA256 = "prov1"
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "shared"))
	e.put(t, tenantID, registryID, "demo", w1)
	e.put(t, tenantID, registryID, "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "shared"))

	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", (&recorder{}).delete); !errors.Is(err, pypipackage.ErrNotRemoved) {
		t.Fatalf("purge of an active release: err = %v, want ErrNotRemoved", err)
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}

	rec := &recorder{}
	rel, n, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", rec.delete)
	if err != nil || rel.State != pypipackage.ReleasePurged || n != 2 {
		t.Fatalf("PurgeRelease = %+v, %d, %v", rel, n, err)
	}
	if !rec.has(registryID, "w1") || !rec.has(registryID, "metaw1") || !rec.has(registryID, "prov1") {
		t.Fatalf("deleted %v, want the wheel, its metadata and its provenance", rec.keys)
	}
	if rec.has(registryID, "shared") {
		t.Fatalf("deleted %v: the sdist's bytes are still referenced by 2.0.0", rec.keys)
	}
	if !e.tombstoned(t, tenantID, registryID, "demo", "1.0.0") {
		t.Fatal("the purged version has no tombstone")
	}
	if cleared, err := e.tomb.ClearRemoved(ctx, tenantID, registryID, ecosystem.PyPI, "demo", "1.0.0"); err != nil || cleared {
		t.Fatalf("ClearRemoved on a purged tombstone = %v, %v, want it kept", cleared, err)
	}
	// Uploading the purged version, or one of its filenames, never works.
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "new"), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
		t.Fatalf("re-upload of a purged filename: err = %v, want ErrFileRemoved", err)
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1", "demo-1.tar.gz", "new"), noop); !errors.Is(err, pypipackage.ErrReleaseRemoved) {
		t.Fatalf("upload of the purged version: err = %v, want ErrReleaseRemoved", err)
	}

	// Repeating the purge repeats the delete (a failed one is retried).
	again := &recorder{}
	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", again.delete); err != nil || !again.has(registryID, "w1") {
		t.Fatalf("repeated purge deleted %v, %v, want the objects again", again.keys, err)
	}

	// The last referencing file goes: now the shared object is deleted.
	last := &recorder{}
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, "demo", "admin", last.delete); err != nil {
		t.Fatalf("PurgePackage: %v", err)
	}
	if !last.has(registryID, "shared") {
		t.Fatalf("deleted %v, want the shared object once its last file is purged", last.keys)
	}
	if !e.tombstoned(t, tenantID, registryID, "demo", "2.0.0") {
		t.Fatal("PurgePackage left no tombstone")
	}
	if ok, err := e.store.AllVersionsPurged(ctx, tenantID, "demo"); err != nil || !ok {
		t.Fatalf("AllVersionsPurged = %v, %v, want true", ok, err)
	}
	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "9.9.9", "admin", nil); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("purge of an unknown release: err = %v, want ErrNotFound", err)
	}
}

// Purging a failing delete leaves the content purged, so a restore cannot
// bring back a release whose objects are going, and the call can be repeated.
func TestStore_PurgeDeleteFailureIsRetried(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "a"))
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	failing := func(context.Context, []string) error { return errors.New("storage down") }
	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", failing); err == nil {
		t.Fatal("PurgeRelease succeeded with a failing delete")
	}
	if _, _, err := e.store.RestoreRelease(ctx, tenantID, registryID, "demo", "1.0.0", time.Time{}); !errors.Is(err, pypipackage.ErrPurged) {
		t.Fatalf("restore after a half-done purge: err = %v, want ErrPurged", err)
	}
	rec := &recorder{}
	if _, _, err := e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", rec.delete); err != nil || !rec.has(registryID, "a") {
		t.Fatalf("retry deleted %v, %v", rec.keys, err)
	}
}

// Purging one removed file works on its own and is repeatable; a ready file
// is refused.
func TestStore_PurgeFile(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "a"))

	if _, err := e.store.PurgeFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin", nil); !errors.Is(err, pypipackage.ErrNotRemoved) {
		t.Fatalf("purge of a ready file: err = %v, want ErrNotRemoved", err)
	}
	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rec := &recorder{}
		f, err := e.store.PurgeFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin", rec.delete)
		if err != nil || f.State != pypipackage.StatePurged || !rec.has(registryID, "a") {
			t.Fatalf("PurgeFile #%d = %+v, %v, deleted %v", i, f, err, rec.keys)
		}
	}
	if _, err := e.store.PurgeFile(ctx, tenantID, registryID, "demo", "nope.tar.gz", "admin", nil); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("purge of an unknown file: err = %v, want ErrNotFound", err)
	}
}

// A claim whose upload died stays pending (and answers ErrFilePending) until
// the reaper deletes it after the grace period. The reaper never touches
// ready, removed or purged rows, and deletes only objects nothing else uses.
func TestStore_ReapPending(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	// The sdist of 1.0.0 is ready; 2.0.0 has a ready file; 3.0.0 and its
	// sibling are removed and purged.
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "kept"))
	e.put(t, tenantID, registryID, "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "ready2"))
	e.put(t, tenantID, registryID, "demo", testFile("3.0.0", "demo-3.0.0.tar.gz", "gone3"))
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "3.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	e.store.PurgeRelease(ctx, tenantID, registryID, "demo", "3.0.0", "admin", nil) //nolint:errcheck // asserted below through the file state

	// Crashed uploads: a wheel of a new release (its own bytes), a wheel
	// whose bytes a ready file shares, and a fresh claim.
	crash := func(f pypipackage.File) pypipackage.PendingClaim {
		t.Helper()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			_, _, _ = e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", f, func(context.Context) error { panic("crashed") })
		}()
		wg.Wait()
		if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", f, noop); !errors.Is(err, pypipackage.ErrFilePending) {
			t.Fatalf("upload over the crashed claim of %s: err = %v, want ErrFilePending", f.Filename, err)
		}
		stale, err := e.store.ListStalePending(ctx, time.Now().Add(time.Hour), 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range stale {
			if c.TenantID == tenantID && c.Filename == f.Filename {
				return c
			}
		}
		t.Fatalf("no pending claim of %s listed", f.Filename)
		return pypipackage.PendingClaim{}
	}
	own := crash(testWheel("4.0.0", "demo-4.0.0-py3-none-any.whl", "own4"))
	sharing := crash(testWheel("1.0.0", "demo-1.0.0-py3-none-any.whl", "kept"))
	fresh := crash(testWheel("5.0.0", "demo-5.0.0-py3-none-any.whl", "fresh5"))
	for _, c := range []pypipackage.PendingClaim{own, sharing} {
		if _, err := e.database.NewRaw("UPDATE pypi_package_files SET pending_since = now() - interval '1 hour' WHERE id = ?", c.ID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	cutoff := time.Now().Add(-15 * time.Minute)
	listed, err := e.store.ListStalePending(ctx, cutoff, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for _, c := range listed {
		if c.TenantID == tenantID {
			mine = append(mine, c.Filename)
		}
	}
	slices.Sort(mine)
	if want := []string{"demo-1.0.0-py3-none-any.whl", "demo-4.0.0-py3-none-any.whl"}; !slices.Equal(mine, want) {
		t.Fatalf("stale claims = %v, want %v (not the fresh one, no ready row)", mine, want)
	}

	rec := &recorder{}
	if ok, err := e.store.ReapPending(ctx, fresh, cutoff, rec.delete); err != nil || ok {
		t.Fatalf("ReapPending(fresh) = %v, %v, want false", ok, err)
	}
	if ok, err := e.store.ReapPending(ctx, own, cutoff, rec.delete); err != nil || !ok {
		t.Fatalf("ReapPending(own) = %v, %v, want true", ok, err)
	}
	if !rec.has(registryID, "own4") || !rec.has(registryID, "metaown4") {
		t.Fatalf("deleted %v, want the claim's own objects", rec.keys)
	}
	if ok, err := e.store.ReapPending(ctx, sharing, cutoff, rec.delete); err != nil || !ok {
		t.Fatalf("ReapPending(sharing) = %v, %v, want true", ok, err)
	}
	if rec.has(registryID, "kept") || rec.has(registryID, "ready2") || rec.has(registryID, "gone3") || rec.has(registryID, "fresh5") {
		t.Fatalf("deleted %v: the reaper touched content that is not the reaped claims' own", rec.keys)
	}
	// Reaping again finds nothing, and the freed names upload.
	if ok, err := e.store.ReapPending(ctx, own, cutoff, rec.delete); err != nil || ok {
		t.Fatalf("second ReapPending = %v, %v, want false", ok, err)
	}
	e.put(t, tenantID, registryID, "demo", testWheel("4.0.0", "demo-4.0.0-py3-none-any.whl", "own4"))
	// Ready, removed and purged rows are as they were.
	for _, name := range []string{"demo-1.0.0.tar.gz", "demo-2.0.0.tar.gz"} {
		if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", name); err != nil {
			t.Fatalf("ready file %s after the reap: %v", name, err)
		}
	}
	if _, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("3.0.0", "demo-3.0.0.tar.gz", "gone3"), noop); !errors.Is(err, pypipackage.ErrFileRemoved) {
		t.Fatalf("purged filename after the reap: err = %v, want ErrFileRemoved", err)
	}
}

// An upload that was reaped while it wrote its content does not publish a
// file without content: its finish finds the claim gone.
func TestStore_ReapDuringUploadLosesTheClaim(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	_, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "slow"), func(ctx context.Context) error {
		claims, err := e.store.ListStalePending(ctx, time.Now().Add(time.Hour), 1000)
		if err != nil {
			return err
		}
		for _, c := range claims {
			if c.TenantID != tenantID {
				continue
			}
			if ok, err := e.store.ReapPending(ctx, c, time.Now().Add(time.Hour), (&recorder{}).delete); err != nil || !ok {
				t.Errorf("ReapPending = %v, %v, want true", ok, err)
			}
		}
		return nil
	})
	if !errors.Is(err, pypipackage.ErrClaimLost) {
		t.Fatalf("PutFile err = %v, want ErrClaimLost", err)
	}
	if _, err := e.store.GetFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetFile after the lost claim: err = %v, want ErrNotFound", err)
	}
}

// An upload's claim waits while a purge decides and deletes objects, so it
// cannot start owning an object that is being deleted.
func TestStore_ClaimWaitsForBlobDelete(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "bytes"))
	if _, err := e.store.RemoveFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin"); err != nil {
		t.Fatal(err)
	}

	deleting, release := make(chan struct{}), make(chan struct{})
	purged := make(chan error, 1)
	go func() {
		_, err := e.store.PurgeFile(ctx, tenantID, registryID, "demo", "demo-1.0.0.tar.gz", "admin", func(context.Context, []string) error {
			close(deleting)
			<-release
			return nil
		})
		purged <- err
	}()
	<-deleting

	claimed := make(chan struct{})
	uploaded := make(chan error, 1)
	go func() {
		_, _, err := e.store.PutFile(ctx, tenantID, registryID, "demo", "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "bytes"), func(context.Context) error {
			close(claimed)
			return nil
		})
		uploaded <- err
	}()
	select {
	case <-claimed:
		t.Fatal("an upload claimed the same bytes while they were being deleted")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-purged; err != nil {
		t.Fatalf("PurgeFile: %v", err)
	}
	select {
	case <-claimed:
	case <-time.After(10 * time.Second):
		t.Fatal("the upload never got its claim after the delete finished")
	}
	if err := <-uploaded; err != nil {
		t.Fatalf("PutFile: %v", err)
	}
}

// A removal and an upload to the same release race: whatever the order, no
// ready file is left in a removed release.
func TestStore_ConcurrentRemovalAndUpload(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for i := 0; i < 8; i++ {
		name := uniq("race")
		e.put(t, tenantID, registryID, name, testFile("1.0.0", name+"-1.0.0.tar.gz", "s"+name))
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _, _ = e.store.PutFile(ctx, tenantID, registryID, name, name, testWheel("1.0.0", name+"-1.0.0-py3-none-any.whl", "w"+name), noop)
		}()
		go func() {
			defer wg.Done()
			_, _ = e.store.RemoveRelease(ctx, tenantID, registryID, name, "1.0.0", "admin", "")
		}()
		wg.Wait()
		files, err := e.store.ListFiles(ctx, tenantID, registryID, name)
		if err != nil || len(files) != 0 {
			t.Fatalf("%s: ListFiles = %v, %v, want no ready file in a removed release", name, files, err)
		}
		if !e.tombstoned(t, tenantID, registryID, name, "1.0.0") {
			t.Fatalf("%s: removed release is not tombstoned", name)
		}
	}
}

// A registry purge deletes the registry's rows through the hook and keeps
// the tombstones.
func TestPurgeHook_DeletesRowsAndKeepsTombstones(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()
	e.put(t, tenantID, registryID, "demo", testFile("1.0.0", "demo-1.0.0.tar.gz", "a"))
	e.put(t, tenantID, registryID, "demo", testFile("2.0.0", "demo-2.0.0.tar.gz", "b"))
	if _, err := e.store.RemoveRelease(ctx, tenantID, registryID, "demo", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	hook := pypipackage.NewPurgeHook(e.store)
	reg, err := e.regs.Get(ctx, tenantID, registryID)
	if err != nil {
		t.Fatal(err)
	}
	if hook.Ecosystem() != string(ecosystem.PyPI) {
		t.Fatalf("hook ecosystem = %q", hook.Ecosystem())
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := hook.PurgeRegistry(ctx, reg); err != nil {
			t.Fatalf("hook #%d: %v", i, err)
		}
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "demo"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetPackage after the hook: err = %v, want ErrNotFound", err)
	}
	if !e.tombstoned(t, tenantID, registryID, "demo", "1.0.0") {
		t.Fatal("the registry purge deleted a tombstone")
	}
}
