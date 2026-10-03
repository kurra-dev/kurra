package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

const (
	vendor = "acme"
	name   = "widgets"
)

// publishDigest publishes version with the given content digest, as the
// upload route does.
func (e env) publishDigest(t *testing.T, tenantID, registryID, version, digest string) composerpackage.Version {
	t.Helper()
	v := testVersion(t, version)
	v.ContentDigest = digest
	_, out, err := e.store.PublishVersion(context.Background(), tenantID, registryID, vendor, name, v, noop)
	if err != nil {
		t.Fatalf("publish %s: %v", version, err)
	}
	return out
}

func (e env) tombstoned(t *testing.T, tenantID, registryID, version string) bool {
	t.Helper()
	ok, err := e.tomb.IsTombstoned(context.Background(), tenantID, registryID, registries.Composer, vendor+"/"+name, version)
	if err != nil {
		t.Fatalf("IsTombstoned(%s): %v", version, err)
	}
	return ok
}

func (e env) tombstoneKind(t *testing.T, tenantID, registryID string) map[string]tombstones.Kind {
	t.Helper()
	page, err := e.tomb.List(context.Background(), tenantID, registryID, tombstones.Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]tombstones.Kind{}
	for _, r := range page.Records {
		out[r.VersionKey] = r.Kind
	}
	return out
}

func deleteInto(deleted *[]string) func(context.Context, []string) error {
	return func(_ context.Context, keys []string) error {
		*deleted = append(*deleted, keys...)
		return nil
	}
}

// A removal turns the row removed and writes the removed tombstone on the
// normalized version in one step: every spelling of the release is then
// refused at the claim, other versions are unaffected, and a package or
// registry of another tenant cannot be reached.
func TestStore_RemoveVersion_TombstonesTheNormalizedRelease(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "1.1.0", "b")

	otherTenant := e.tenant(t)
	if _, _, err := e.store.RemoveVersion(ctx, otherTenant, registryID, vendor, name, "1.0.0", "x", ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("another tenant's removal: err = %v, want ErrNotFound", err)
	}
	otherRegistry := e.hostedRegistry(t, tenantID)
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, otherRegistry, vendor, name, "1.0.0", "x", ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("another registry's removal: err = %v, want ErrNotFound", err)
	}
	if got := e.versionState(t, registryID, "1.0.0"); got != composerpackage.StateReady {
		t.Fatalf("state after the refused removals = %s", got)
	}

	pkgBefore, err := e.store.GetPackage(ctx, tenantID, registryID, vendor, name)
	if err != nil {
		t.Fatal(err)
	}
	_, removed, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "v1.0.0.0", "admin-1", "bad")
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if removed.State != composerpackage.StateRemoved || removed.RemovedBy != "admin-1" || removed.RemovedAt == nil {
		t.Fatalf("removed version = %+v", removed)
	}
	if got := e.versionState(t, registryID, "1.0.0"); got != composerpackage.StateRemoved {
		t.Fatalf("state = %s, want removed", got)
	}
	for _, spelling := range []string{"1.0.0", "v1.0.0", "1.0", "1.0.0.0", "V1.0.0"} {
		if !e.tombstoned(t, tenantID, registryID, spelling) {
			t.Errorf("spelling %q is not tombstoned", spelling)
		}
		v := testVersion(t, spelling)
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, v, func(context.Context) error {
			t.Errorf("the store callback ran for the removed version %q", spelling)
			return nil
		})
		if !errors.Is(err, composerpackage.ErrVersionRemoved) {
			t.Errorf("publish %q over a removed release: err = %v, want ErrVersionRemoved", spelling, err)
		}
	}
	if e.tombstoned(t, tenantID, registryID, "1.1.0") {
		t.Fatal("another version was tombstoned")
	}
	// A removal moves what the package serves.
	pkgAfter, err := e.store.GetPackage(ctx, tenantID, registryID, vendor, name)
	if err != nil || pkgAfter.Revision <= pkgBefore.Revision || !pkgAfter.UpdatedAt.After(pkgBefore.UpdatedAt) {
		t.Fatalf("package after the removal = %+v (was %+v), %v", pkgAfter, pkgBefore, err)
	}
	// Reads see only the ready version, and the package stays listed.
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, vendor, name)
	if err != nil || len(versions) != 1 || versions[0].Version != "1.1.0" {
		t.Fatalf("ListVersions = %+v, %v", versions, err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, vendor, name, "1.0.0"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a removed version: err = %v", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "x", ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("second removal: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "not a version", "x", ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("removal of an invalid version: err = %v, want ErrNotFound", err)
	}
}

// Removing every version keeps the package row: the name stays the registry's
// and lists no version.
func TestStore_RemovePackage_KeepsTheRow(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "dev-main", "b")
	e.publishDigest(t, tenantID, registryID, "dev-main", "c") // supersedes "b"
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "x", ""); err != nil {
		t.Fatal(err)
	}
	e.publishDigest(t, tenantID, registryID, "2.0.0", "d")

	_, removed, err := e.store.RemovePackage(ctx, tenantID, registryID, vendor, name, "admin", "")
	if err != nil || len(removed) != 2 {
		t.Fatalf("RemovePackage = %+v, %v; want the two versions still ready", removed, err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, vendor, name, "admin", ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, vendor, name)
	if err != nil || len(versions) != 0 {
		t.Fatalf("ListVersions = %+v, %v; want an empty list", versions, err)
	}
	names, _, err := e.store.ListNames(ctx, tenantID, registryID)
	if err != nil || len(names) != 1 {
		t.Fatalf("ListNames = %v, %v; want the name kept", names, err)
	}
	if got := e.tombstoneKind(t, tenantID, registryID); len(got) != 2 {
		t.Fatalf("tombstones = %v, want the two releases and no dev version", got)
	}
}

// A dev version is a branch: it is never tombstoned, the uploads it superseded
// are removed with it, and it can be uploaded again.
func TestStore_RemoveVersion_DevVersionIsNotTombstoned(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	one, two, three := sha("1"), sha("2"), sha("3")
	e.publishDigest(t, tenantID, registryID, "dev-main", one)
	e.publishDigest(t, tenantID, registryID, "dev-main", two)

	if _, err := e.store.GetVersionByReference(ctx, tenantID, registryID, vendor, name, "dev-main", composerpackage.Reference(one)); err != nil {
		t.Fatalf("the superseded upload before the removal: %v", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "dev-main", "admin", ""); err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	for _, d := range []string{one, two} {
		if _, err := e.store.GetVersionByReference(ctx, tenantID, registryID, vendor, name, "dev-main", composerpackage.Reference(d)); !errors.Is(err, composerpackage.ErrNotFound) {
			t.Fatalf("upload %q after the removal: err = %v, want ErrNotFound", d, err)
		}
	}
	if len(e.tombstoneKind(t, tenantID, registryID)) != 0 {
		t.Fatal("a dev version was tombstoned")
	}
	e.publishDigest(t, tenantID, registryID, "dev-main", three)
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "dev-main", time.Now().Add(-time.Hour)); !errors.Is(err, composerpackage.ErrVersionExists) {
		t.Fatalf("restore over a newer upload: err = %v, want ErrVersionExists", err)
	}
}

// sha is a 64-digit content digest made of c.
func sha(c string) string { return strings.Repeat(c, 64) }

// Restore brings a release back inside the window and clears its removed
// tombstone, refuses one past it, and never restores a purged version.
func TestStore_RestoreVersion(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "a")

	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, composerpackage.ErrNotRemoved) {
		t.Fatalf("restore of a ready version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "9.9.9", time.Now().Add(-time.Hour)); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	pkgBefore, _ := e.store.GetPackage(ctx, tenantID, registryID, vendor, name)

	// A cutoff after the removal: the retention period has ended.
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", time.Now().Add(time.Hour)); !errors.Is(err, composerpackage.ErrRetentionEnded) {
		t.Fatalf("restore past retention: err = %v, want ErrRetentionEnded", err)
	}
	// Another tenant cannot restore it.
	if _, _, err := e.store.RestoreVersion(ctx, e.tenant(t), registryID, vendor, name, "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("another tenant's restore: err = %v, want ErrNotFound", err)
	}

	_, restored, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "v1.0", time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if restored.State != composerpackage.StateReady || restored.RemovedAt != nil || restored.RemovedBy != "" {
		t.Fatalf("restored version = %+v", restored)
	}
	if e.tombstoned(t, tenantID, registryID, "1.0.0") {
		t.Fatal("the removed tombstone survived the restore")
	}
	pkgAfter, _ := e.store.GetPackage(ctx, tenantID, registryID, vendor, name)
	if pkgAfter.Revision <= pkgBefore.Revision {
		t.Fatalf("revision %d after the restore, was %d", pkgAfter.Revision, pkgBefore.Revision)
	}
	// It exists again: the claim says duplicate, not removed.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, testVersion(t, "1.0.0"), noop); !errors.Is(err, composerpackage.ErrVersionExists) {
		t.Fatalf("publish over the restored version: err = %v, want ErrVersionExists", err)
	}

	// Purged: no restore.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, composerpackage.ErrPurged) {
		t.Fatalf("restore of a purged version: err = %v, want ErrPurged", err)
	}
}

// Restoring a dev version brings back its newest removed upload, and the
// uploads removed with it are superseded again.
func TestStore_RestoreVersion_Dev(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "dev-main", sha("1"))
	e.publishDigest(t, tenantID, registryID, "dev-main", sha("2"))
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "dev-main", "admin", ""); err != nil {
		t.Fatal(err)
	}
	_, restored, err := e.store.RestoreVersion(ctx, tenantID, registryID, vendor, name, "dev-main", time.Now().Add(-time.Hour))
	if err != nil || restored.ContentDigest != sha("2") || restored.State != composerpackage.StateReady {
		t.Fatalf("RestoreVersion = %+v, %v; want the newest upload ready", restored, err)
	}
	old, err := e.store.GetVersionByReference(ctx, tenantID, registryID, vendor, name, "dev-main", composerpackage.Reference(sha("1")))
	if err != nil || old.State != composerpackage.StateSuperseded || old.RemovedAt == nil || time.Since(*old.RemovedAt) > time.Minute {
		t.Fatalf("the earlier upload = %+v, %v; want superseded with a fresh window", old, err)
	}
}

// A purge marks the removed row purged, upgrades the tombstone to purged
// (permanent), deletes the content nothing else references and keeps content a
// live version shares; purging purged content repeats the delete.
func TestStore_PurgeVersion(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "shared")
	e.publishDigest(t, tenantID, registryID, "1.1.0", "shared")
	e.publishDigest(t, tenantID, registryID, "1.2.0", "own")

	var deleted []string
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.2.0", "admin", deleteInto(&deleted)); !errors.Is(err, composerpackage.ErrNotRemoved) {
		t.Fatalf("purge of a ready version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "9.9.9", "admin", deleteInto(&deleted)); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("purge of an unknown version: err = %v, want ErrNotFound", err)
	}
	for _, v := range []string{"1.0.0", "1.2.0"} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(deleted) != 0 {
		t.Fatalf("a refused purge deleted %v", deleted)
	}

	// 1.0.0 shares its content with the ready 1.1.0.
	if _, _, err := e.store.PurgeVersion(ctx, e.tenant(t), registryID, vendor, name, "1.0.0", "admin", deleteInto(&deleted)); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("another tenant's purge: err = %v, want ErrNotFound", err)
	}
	if _, purged, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", deleteInto(&deleted)); err != nil || purged.State != composerpackage.StatePurged {
		t.Fatalf("PurgeVersion = %+v, %v", purged, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a purge deleted %v, but the content is shared with a live version", deleted)
	}
	if e.tombstoneKind(t, tenantID, registryID)["1.0.0.0"] != tombstones.KindPurged {
		t.Fatalf("tombstones = %v, want 1.0.0.0 purged", e.tombstoneKind(t, tenantID, registryID))
	}
	// The unshared one is deleted, and a retry of a failed delete repeats it.
	failing := func(context.Context, []string) error { return errors.New("storage down") }
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.2.0", "admin", failing); err == nil {
		t.Fatal("a failed delete reported success")
	}
	if got := e.versionState(t, registryID, "1.2.0"); got != composerpackage.StatePurged {
		t.Fatalf("state after the failed delete = %s, want purged", got)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.2.0", "admin", deleteInto(&deleted)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != composerpackage.BlobKey(registryID, "own") {
		t.Fatalf("deleted = %v, want only the unshared content", deleted)
	}
	// The permanent tombstone refuses every spelling.
	for _, s := range []string{"1.0.0", "v1.0", "1.0.0.0"} {
		if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, testVersion(t, s), noop); !errors.Is(err, composerpackage.ErrVersionRemoved) {
			t.Fatalf("publish %q over a purged release: err = %v", s, err)
		}
	}
}

// PurgePackage refuses while a version is still published and otherwise
// purges every removed version, dev uploads included.
func TestStore_PurgePackage(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "dev-main", "b")
	e.publishDigest(t, tenantID, registryID, "dev-main", "c")

	var deleted []string
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, vendor, name, "admin", deleteInto(&deleted)); !errors.Is(err, composerpackage.ErrNotRemoved) {
		t.Fatalf("purge with published versions: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, vendor, name, "admin", deleteInto(&deleted)); !errors.Is(err, composerpackage.ErrNotRemoved) {
		t.Fatalf("purge with a published dev version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, vendor, name, "admin", ""); err != nil {
		t.Fatal(err)
	}
	_, purged, err := e.store.PurgePackage(ctx, tenantID, registryID, vendor, name, "admin", deleteInto(&deleted))
	if err != nil || len(purged) != 3 {
		t.Fatalf("PurgePackage = %+v, %v; want the release and both dev uploads", purged, err)
	}
	if len(deleted) != 3 {
		t.Fatalf("deleted = %v, want all three objects", deleted)
	}
	if got := e.tombstoneKind(t, tenantID, registryID); len(got) != 1 || got["1.0.0.0"] != tombstones.KindPurged {
		t.Fatalf("tombstones = %v, want the release purged and no dev tombstone", got)
	}
	if ok, err := e.store.AllVersionsPurged(ctx, tenantID, vendor+"/"+name); err != nil || !ok {
		t.Fatalf("AllVersionsPurged = %v, %v", ok, err)
	}
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, vendor, name, "admin", deleteInto(&deleted)); err != nil {
		t.Fatalf("a repeated purge: %v", err)
	}
}

// AllVersionsPurged looks across the tenant's registries and every state.
func TestStore_AllVersionsPurged(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	first, second := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	purged := func() bool {
		ok, err := e.store.AllVersionsPurged(ctx, tenantID, "Acme/Widgets")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !purged() {
		t.Fatal("a name with no rows must count as purged")
	}
	e.publishDigest(t, tenantID, first, "1.0.0", "a")
	e.publishDigest(t, tenantID, second, "1.0.0", "a")
	for _, r := range []string{first, second} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, r, vendor, name, "1.0.0", "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if purged() {
		t.Fatal("removed rows reported purged")
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, first, vendor, name, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if purged() {
		t.Fatal("a package purged in one registry only reported purged")
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, second, vendor, name, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if !purged() {
		t.Fatal("a package purged everywhere was not reported purged")
	}
	// Another tenant's rows do not count.
	other := e.tenant(t)
	e.publishDigest(t, other, e.hostedRegistry(t, other), "1.0.0", "a")
	if !purged() {
		t.Fatal("another tenant's package changed the answer")
	}
}

// An upload's claim waits while a purge decides which objects are unreferenced
// and deletes them, so the claim cannot adopt content that is about to go: the
// claim, and the write of its content, come after the delete.
func TestStore_ClaimWaitsForAContentDelete(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "same")
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	inDelete, release := make(chan struct{}), make(chan struct{})
	var deleted atomic.Bool
	purgeDone := make(chan error, 1)
	go func() {
		_, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", func(context.Context, []string) error {
			close(inDelete)
			<-release
			deleted.Store(true)
			return nil
		})
		purgeDone <- err
	}()
	<-inDelete

	var storedAfterDelete atomic.Bool
	publishDone := make(chan error, 1)
	go func() {
		v := testVersion(t, "2.0.0")
		v.ContentDigest = "same"
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, v, func(context.Context) error {
			storedAfterDelete.Store(deleted.Load())
			return nil
		})
		publishDone <- err
	}()
	select {
	case err := <-publishDone:
		t.Fatalf("the claim finished while the delete was running: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-purgeDone; err != nil {
		t.Fatalf("purge: %v", err)
	}
	if err := <-publishDone; err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !storedAfterDelete.Load() {
		t.Fatal("the upload wrote its content before the delete finished")
	}
}

// ListStalePending lists only pending claims older than the cutoff and never a
// ready, superseded, removed or purged row; ReapPending deletes the claim and
// the package row it alone kept, and never touches anything else.
func TestStore_Reaper(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "ready")
	e.publishDigest(t, tenantID, registryID, "2.0.0", "removed")
	e.publishDigest(t, tenantID, registryID, "3.0.0", "purged")
	e.publishDigest(t, tenantID, registryID, "dev-main", "old")
	e.publishDigest(t, tenantID, registryID, "dev-main", "new")
	for _, v := range []string{"2.0.0", "3.0.0"} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "3.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}

	// A claim of a package with nothing else, and one next to ready versions.
	var wg sync.WaitGroup
	for _, c := range []struct{ vendor, name, version, digest string }{
		{"acme", "lonely", "1.0.0", "lonely"},
		{vendor, name, "4.0.0", "dying"},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			v := testVersion(t, c.version)
			v.ContentDigest = c.digest
			_, _, _ = e.store.PublishVersion(ctx, tenantID, registryID, c.vendor, c.name, v, func(context.Context) error { panic("crashed") })
		}()
	}
	wg.Wait()

	mine := func(cutoff time.Time) []composerpackage.PendingClaim {
		all, err := e.store.ListStalePending(ctx, cutoff, 100000)
		if err != nil {
			t.Fatal(err)
		}
		var out []composerpackage.PendingClaim
		for _, c := range all {
			if c.TenantID == tenantID {
				out = append(out, c)
			}
		}
		return out
	}
	if got := mine(time.Now().Add(-time.Hour)); len(got) != 0 {
		t.Fatalf("fresh claims listed as stale: %+v", got)
	}
	stale := mine(time.Now().Add(time.Hour))
	if len(stale) != 2 {
		t.Fatalf("stale = %+v, want exactly the two pending claims", stale)
	}
	var deleted []string
	cutoff := time.Now().Add(time.Hour)
	for _, c := range stale {
		reaped, err := e.store.ReapPending(ctx, c, cutoff, deleteInto(&deleted))
		if err != nil || !reaped {
			t.Fatalf("ReapPending(%+v) = %v, %v", c, reaped, err)
		}
		// Reaping twice finds nothing.
		if reaped, err := e.store.ReapPending(ctx, c, cutoff, deleteInto(&deleted)); err != nil || reaped {
			t.Fatalf("second ReapPending = %v, %v", reaped, err)
		}
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted = %v, want the two claims' own objects", deleted)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "acme", "lonely"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("the package only the claim kept: err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, vendor, name); err != nil {
		t.Fatalf("the package with other versions: %v", err)
	}
	for v, want := range map[string]string{
		"1.0.0": composerpackage.StateReady, "2.0.0": composerpackage.StateRemoved, "3.0.0": composerpackage.StatePurged,
	} {
		if got := e.versionState(t, registryID, v); got != want {
			t.Fatalf("state of %s = %s, want %s", v, got, want)
		}
	}
	if got := mine(cutoff); len(got) != 0 {
		t.Fatalf("claims left after the reap: %+v", got)
	}
	// A reaped version uploads again.
	e.publishDigest(t, tenantID, registryID, "4.0.0", "retry")
}

// A claim that finishes before the reaper looks at it is not reaped, and one a
// reaper took loses its upload with ErrClaimLost.
func TestStore_ReapPending_RespectsAFinishedUpload(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)

	started, finish := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		v := testVersion(t, "1.0.0")
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, v, func(context.Context) error {
			close(started)
			<-finish
			return nil
		})
		done <- err
	}()
	<-started
	var claim composerpackage.PendingClaim
	all, err := e.store.ListStalePending(ctx, time.Now().Add(time.Hour), 100000)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.TenantID == tenantID {
			claim = c
		}
	}
	if claim.ID == "" {
		t.Fatal("the in-flight claim was not listed")
	}
	// The reaper reads the claim as stale, then the upload finishes first.
	if reaped, err := e.store.ReapPending(ctx, claim, time.Now().Add(-time.Hour), nil); err != nil || reaped {
		t.Fatalf("ReapPending with a cutoff before the claim = %v, %v; want skipped", reaped, err)
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatalf("publish: %v", err)
	}
	if reaped, err := e.store.ReapPending(ctx, claim, time.Now().Add(time.Hour), nil); err != nil || reaped {
		t.Fatalf("ReapPending of a finished upload = %v, %v; want skipped", reaped, err)
	}
	if got := e.versionState(t, registryID, "1.0.0"); got != composerpackage.StateReady {
		t.Fatalf("state = %s, want ready", got)
	}
}

// Removals racing publishes of the same package never leave a version both
// served and tombstoned, and a removed release is never published again.
func TestStore_ConcurrentRemovalAndPublish(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "seed")

	versions := []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn()
		}()
	}
	run(func() { _, _, _ = e.store.RemovePackage(ctx, tenantID, registryID, vendor, name, "admin", "") })
	run(func() { _, _, _ = e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, "1.0.0", "admin", "") })
	for _, v := range versions[1:] {
		run(func() {
			_, _, _ = e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, testVersion(t, v), noop)
		})
	}
	close(start)
	wg.Wait()

	for _, v := range versions {
		state := ""
		_, getErr := e.store.GetVersion(ctx, tenantID, registryID, vendor, name, v)
		if getErr == nil {
			state = composerpackage.StateReady
		}
		if tombed := e.tombstoned(t, tenantID, registryID, v); tombed && state == composerpackage.StateReady {
			t.Fatalf("version %s is both served and tombstoned", v)
		}
		if row := e.versionStateOrNone(t, registryID, v); row == composerpackage.StateRemoved && !e.tombstoned(t, tenantID, registryID, v) {
			t.Fatalf("version %s is removed without a tombstone", v)
		}
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, vendor, name, testVersion(t, "1.0.0"), noop); !errors.Is(err, composerpackage.ErrVersionRemoved) {
		t.Fatalf("publish over the removed seed: err = %v, want ErrVersionRemoved", err)
	}
}

func (e env) versionStateOrNone(t *testing.T, registryID, version string) string {
	t.Helper()
	var states []string
	err := e.db.NewRaw("SELECT state FROM composer_package_versions WHERE registry_id = ? AND version = ?", registryID, version).
		Scan(context.Background(), &states)
	if err != nil || len(states) == 0 {
		return ""
	}
	return states[0]
}

// A registry purge deletes the package and version rows through its hook and
// leaves the tombstones.
func TestStore_RegistryPurgeKeepsTombstones(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	e.publishDigest(t, tenantID, registryID, "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "1.1.0", "b")
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, vendor, name, v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, vendor, name, "1.1.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	reg, err := e.regs.Get(ctx, tenantID, registryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := composerpackage.NewPurgeHook(e.store).PurgeRegistry(ctx, reg); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, vendor, name); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("package after the registry purge: err = %v", err)
	}
	if got := e.tombstoneKind(t, tenantID, registryID); got["1.0.0.0"] != tombstones.KindRemoved || got["1.1.0.0"] != tombstones.KindPurged {
		t.Fatalf("tombstones = %v, want both kept", got)
	}
	// Idempotent.
	if err := composerpackage.NewPurgeHook(e.store).PurgeRegistry(ctx, reg); err != nil {
		t.Fatalf("second PurgeRegistry: %v", err)
	}
}
