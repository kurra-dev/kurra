package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// publishDigest publishes a version whose .crate has the given digest.
func (e env) publishDigest(t *testing.T, tenantID, registryID, name, version, digest string) {
	t.Helper()
	v := testVersion(t, version)
	v.ContentDigest = digest
	if _, _, err := e.store.PublishVersion(context.Background(), tenantID, registryID, name, v, noop); err != nil {
		t.Fatalf("publish %s %s: %v", name, version, err)
	}
}

func (e env) tombstoned(t *testing.T, tenantID, registryID, name, version string) bool {
	t.Helper()
	ok, err := e.tomb.IsTombstoned(context.Background(), tenantID, registryID, ecosystem.Cargo, name, version)
	if err != nil {
		t.Fatalf("IsTombstoned: %v", err)
	}
	return ok
}

func (e env) tombstoneKind(t *testing.T, tenantID, registryID, name, version string) tombstones.Kind {
	t.Helper()
	page, err := e.tomb.List(context.Background(), tenantID, registryID, tombstones.Filter{Name: name})
	if err != nil {
		t.Fatalf("List tombstones: %v", err)
	}
	key, _ := tombstones.CanonicalVersion(ecosystem.Cargo, version)
	for _, ts := range page.Records {
		if ts.VersionKey == key {
			return ts.Kind
		}
	}
	return ""
}

// ageRemoval moves the removal of a version back in time.
func (e env) ageRemoval(t *testing.T, registryID, version string, d time.Duration) {
	t.Helper()
	_, err := e.db.NewRaw("UPDATE cargo_package_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE registry_id = ? AND version = ? AND removed_at IS NOT NULL",
		d.Seconds(), registryID, version).Exec(context.Background())
	if err != nil {
		t.Fatalf("age removal: %v", err)
	}
}

// recordingDelete is a deleteBlobs that records the keys it was asked to
// delete.
type recordingDelete struct {
	mu   sync.Mutex
	keys []string
	fail error
}

func (r *recordingDelete) fn(_ context.Context, keys []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = append(r.keys, keys...)
	return r.fail
}

func (r *recordingDelete) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.keys...)
}

func revisionOf(t *testing.T, e env, tenantID, registryID, name string) int64 {
	t.Helper()
	pkg, err := e.store.GetPackage(context.Background(), tenantID, registryID, name)
	if err != nil {
		t.Fatalf("GetPackage: %v", err)
	}
	return pkg.Revision
}

// A removal is soft: the version stays listed but is no longer served, its row
// and a removed tombstone stay, the crate keeps its name, the revision moves,
// and the version can never be published again, in any spelling of the crate
// name or the version.
func TestRemoval_SoftRemovesAndTombstonesTheCanonicalKey(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "My_Crate", "1.0.0+build", "d1")
	e.publishDigest(t, tenantID, registryID, "My_Crate", "2.0.0", "d2")
	before := revisionOf(t, e, tenantID, registryID, "my-crate")

	// Another spelling of the name and of the version finds the same row.
	pkg, v, err := e.store.RemoveVersion(ctx, tenantID, registryID, "MY-CRATE", "1.0.0+other", "user-1", "bad")
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if pkg.Name != "My_Crate" || v.Version != "1.0.0+build" || v.State != cargopackage.StateRemoved || v.RemovedAt == nil || v.RemovedBy != "user-1" {
		t.Fatalf("removed = %+v of %+v", v, pkg)
	}
	if pkg.Revision != before+1 {
		t.Fatalf("revision = %d, want %d", pkg.Revision, before+1)
	}
	if got := e.versionState(t, registryID, "1.0.0+build"); got != cargopackage.StateRemoved {
		t.Fatalf("row state = %q, want removed (rows are kept)", got)
	}
	if k := e.tombstoneKind(t, tenantID, registryID, "my-crate", "1.0.0"); k != tombstones.KindRemoved {
		t.Fatalf("tombstone kind = %q, want removed", k)
	}

	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "My_Crate", "1.0.0+build"); !errors.Is(err, cargopackage.ErrRemoved) {
		t.Fatalf("GetVersion of the removed version: err = %v, want ErrRemoved", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "My_Crate", "2.0.0"); err != nil {
		t.Fatalf("the other version stopped being served: %v", err)
	}
	_, listed, err := e.store.ListVersions(ctx, tenantID, registryID, "my-crate")
	if err != nil || len(listed) != 2 || listed[0].State != cargopackage.StateRemoved || listed[1].State != cargopackage.StateReady {
		t.Fatalf("ListVersions = %+v, %v; want the removed and the ready version", listed, err)
	}
	if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, "my-crate", "1.0.0+build", true); !errors.Is(err, cargopackage.ErrRemoved) {
		t.Fatalf("yank of a removed version: err = %v, want ErrRemoved", err)
	}

	// No spelling can be published again, and the refusal writes nothing.
	for _, name := range []string{"My_Crate", "my-crate", "MY_CRATE"} {
		for _, version := range []string{"1.0.0+build", "1.0.0", "1.0.0+other"} {
			called := false
			_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, name, testVersion(t, version), func(context.Context) error { called = true; return nil })
			if !errors.Is(err, cargopackage.ErrVersionRemoved) || called {
				t.Fatalf("publish %s %s: err = %v, store called = %v; want ErrVersionRemoved without a write", name, version, err, called)
			}
		}
	}
	// A removed version is not removed twice.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "my-crate", "1.0.0", "user-1", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("second removal: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "my-crate", "9.9.9", "user-1", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("removal of an unknown version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "my-crate", "not-a-version", "user-1", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("removal of a malformed version: err = %v, want ErrNotFound", err)
	}

	// Removing the crate removes what is left, keeps its row, and a new
	// version publishes.
	_, removed, err := e.store.RemovePackage(ctx, tenantID, registryID, "MY_CRATE", "user-1", "bad")
	if err != nil || len(removed) != 1 || removed[0].Version != "2.0.0" {
		t.Fatalf("RemovePackage = %+v, %v; want only 2.0.0", removed, err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "my-crate", "user-1", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	e.publishDigest(t, tenantID, registryID, "my-crate", "3.0.0", "d3")
}

// Removal, restore and purge find nothing in another tenant's registry, and
// leave another registry's crate of the same name alone.
func TestRemoval_TenantAndRegistryScope(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	otherReg := e.hostedRegistry(t, otherTenant)
	ctx := context.Background()

	e.publishDigest(t, tenantID, regA, "left-pad", "1.0.0", "d1")
	e.publishDigest(t, tenantID, regB, "left-pad", "1.0.0", "d1")
	e.publishDigest(t, otherTenant, otherReg, "left-pad", "1.0.0", "d1")

	// The other tenant's id with this tenant's registry finds nothing.
	if _, _, err := e.store.RemoveVersion(ctx, otherTenant, regA, "left-pad", "1.0.0", "x", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemoveVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, otherTenant, regA, "left-pad", "x", ""); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemovePackage: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, otherTenant, regA, "left-pad", "1.0.0", time.Now()); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("cross-tenant RestoreVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, otherTenant, regA, "left-pad", "1.0.0", "x", nil); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("cross-tenant PurgeVersion: err = %v, want ErrNotFound", err)
	}

	if _, _, err := e.store.RemoveVersion(ctx, tenantID, regA, "left-pad", "1.0.0", "x", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ tenant, reg string }{{tenantID, regB}, {otherTenant, otherReg}} {
		if _, err := e.store.GetVersion(ctx, c.tenant, c.reg, "left-pad", "1.0.0"); err != nil {
			t.Fatalf("a removal in one registry changed another: %v", err)
		}
		if e.tombstoned(t, c.tenant, c.reg, "left-pad", "1.0.0") {
			t.Fatal("a removal in one registry tombstoned another")
		}
	}
}

// Restore works inside the registry's retention window, clears the removed
// tombstone and brings back the author's own yank flag; outside the window, for
// a purged or a published version it is refused and changes nothing.
func TestRestore_WindowTombstoneAndFlag(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "left-pad", "1.0.0", "d1")
	e.publishDigest(t, tenantID, registryID, "left-pad", "2.0.0", "d2")
	cutoff := registries.RestoreCutoff(30, time.Now())

	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", cutoff); !errors.Is(err, cargopackage.ErrNotRemoved) {
		t.Fatalf("restore of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "9.9.9", cutoff); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v, want ErrNotFound", err)
	}

	// The author yanked the version before it was removed: restore keeps that.
	if _, _, err := e.store.SetYanked(ctx, tenantID, registryID, "left-pad", "1.0.0", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	revision := revisionOf(t, e, tenantID, registryID, "left-pad")
	pkg, v, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0+x", cutoff)
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if v.State != cargopackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" || !v.Yanked {
		t.Fatalf("restored = %+v, want ready, no removal data and the author's yank flag", v)
	}
	if pkg.Revision != revision+1 {
		t.Fatalf("revision = %d, want %d", pkg.Revision, revision+1)
	}
	if e.tombstoned(t, tenantID, registryID, "left-pad", "1.0.0") {
		t.Fatal("the removed tombstone survived the restore")
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("GetVersion after the restore: %v", err)
	}
	// The restored version holds its place: it exists again.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", testVersion(t, "1.0.0"), noop); !errors.Is(err, cargopackage.ErrVersionExists) {
		t.Fatalf("publish over the restored version: err = %v, want ErrVersionExists", err)
	}

	// Past the retention period.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	e.ageRemoval(t, registryID, "1.0.0", 31*24*time.Hour)
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", cutoff); !errors.Is(err, cargopackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: err = %v, want ErrRetentionEnded", err)
	}
	if !e.tombstoned(t, tenantID, registryID, "left-pad", "1.0.0") {
		t.Fatal("a refused restore cleared the tombstone")
	}

	// A purged version cannot be restored, even within the window.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", cutoff); !errors.Is(err, cargopackage.ErrPurged) {
		t.Fatalf("restore after purge: err = %v, want ErrPurged", err)
	}
	if k := e.tombstoneKind(t, tenantID, registryID, "left-pad", "2.0.0"); k != tombstones.KindPurged {
		t.Fatalf("tombstone kind = %q, want purged", k)
	}
}

// Purge deletes only the content no live version references, keeps a
// permanent purged tombstone, needs the version removed first, and is
// repeatable: a failed delete is retried by calling it again.
func TestPurge_DeletesUnreferencedContentAndKeepsTheTombstone(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "left-pad", "1.0.0", "own")
	e.publishDigest(t, tenantID, registryID, "left-pad", "2.0.0", "shared")
	e.publishDigest(t, tenantID, registryID, "right-pad", "1.0.0", "shared") // identical bytes in another crate

	del := &recordingDelete{}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "user-1", del.fn); !errors.Is(err, cargopackage.ErrNotRemoved) {
		t.Fatalf("purge of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "9.9.9", "user-1", del.fn); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("purge of an unknown version: err = %v, want ErrNotFound", err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("a refused purge deleted %v", del.got())
	}

	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", v, "user-1", ""); err != nil {
			t.Fatal(err)
		}
	}
	// A failing delete leaves the version purged and the call repeatable.
	del.fail = errors.New("storage down")
	pkg, v, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "user-1", del.fn)
	if err == nil || v.State != cargopackage.StatePurged || pkg.Name != "left-pad" {
		t.Fatalf("PurgeVersion with a failing delete = %+v, %v; want a purged version and the error", v, err)
	}
	del.fail = nil
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "user-1", del.fn); err != nil {
		t.Fatalf("repeated PurgeVersion: %v", err)
	}
	own := cargopackage.BlobKey(registryID, "own")
	if got := del.got(); len(got) != 2 || got[0] != own || got[1] != own {
		t.Fatalf("deleted keys = %v, want the version's own object twice (failed, then repeated)", got)
	}

	// The shared content stays while right-pad 1.0.0 still references it.
	del = &recordingDelete{}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("purge deleted %v, which another version still references", del.got())
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "right-pad", "1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	// A removed (not yet purged) version still references its content.
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "user-1", del.fn); err != nil || len(del.got()) != 0 {
		t.Fatalf("repeat purge deleted %v, err = %v; right-pad's removed version still references it", del.got(), err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "right-pad", "1.0.0", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if got := del.got(); len(got) != 1 || got[0] != cargopackage.BlobKey(registryID, "shared") {
		t.Fatalf("deleted keys = %v, want the shared object once its last reference is purged", got)
	}

	for _, c := range []struct{ name, version string }{{"left-pad", "1.0.0"}, {"left-pad", "2.0.0"}, {"right-pad", "1.0.0"}} {
		if k := e.tombstoneKind(t, tenantID, registryID, c.name, c.version); k != tombstones.KindPurged {
			t.Fatalf("tombstone of %s %s = %q, want purged", c.name, c.version, k)
		}
		if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, c.name, testVersion(t, c.version), noop); !errors.Is(err, cargopackage.ErrVersionRemoved) {
			t.Fatalf("publish of purged %s %s: err = %v, want ErrVersionRemoved", c.name, c.version, err)
		}
	}
}

// PurgePackage purges every removed version, refuses while one is still
// published, and leaves other crates alone.
func TestPurgePackage(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "left-pad", "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "left-pad", "2.0.0", "b")
	e.publishDigest(t, tenantID, registryID, "other", "1.0.0", "c")
	del := &recordingDelete{}

	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, "left-pad", "u", del.fn); !errors.Is(err, cargopackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage of a published crate: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, "left-pad", "u", del.fn); !errors.Is(err, cargopackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage with one version still published: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "left-pad", "u", ""); err != nil {
		t.Fatal(err)
	}
	_, purged, err := e.store.PurgePackage(ctx, tenantID, registryID, "left-pad", "u", del.fn)
	if err != nil || len(purged) != 2 {
		t.Fatalf("PurgePackage = %+v, %v; want both versions", purged, err)
	}
	if got := del.got(); len(got) != 2 {
		t.Fatalf("deleted keys = %v, want both objects", got)
	}
	if _, _, err := e.store.PurgePackage(ctx, tenantID, registryID, "nothing", "u", del.fn); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("PurgePackage of an unknown crate: err = %v, want ErrNotFound", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "other", "1.0.0"); err != nil {
		t.Fatalf("another crate was touched: %v", err)
	}
}

// The ever-hosted release check: a name is purged when every version of it,
// in every registry of the tenant, is purged.
func TestAllVersionsPurged(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	otherReg := e.hostedRegistry(t, otherTenant)
	ctx := context.Background()

	check := func(tenant, name string, want bool) {
		t.Helper()
		got, err := e.store.AllVersionsPurged(ctx, tenant, name)
		if err != nil || got != want {
			t.Fatalf("AllVersionsPurged(%s) = %v, %v; want %v", name, got, err, want)
		}
	}
	check(tenantID, "left-pad", true) // nothing hosted
	e.publishDigest(t, tenantID, regA, "Left_Pad", "1.0.0", "a")
	e.publishDigest(t, tenantID, regB, "left-pad", "1.0.0", "a")
	e.publishDigest(t, otherTenant, otherReg, "left-pad", "1.0.0", "a")
	check(tenantID, "left-pad", false)

	for _, reg := range []string{regA, regB} {
		if _, _, err := e.store.RemoveVersion(ctx, tenantID, reg, "left-pad", "1.0.0", "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	check(tenantID, "LEFT_PAD", false) // removed is not purged
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, regA, "left-pad", "1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(tenantID, "left-pad", false) // regB's is not
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, regB, "left-pad", "1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(tenantID, "left-pad", true)
	check(otherTenant, "left-pad", false) // another tenant's record is its own
}

// The reaper's store calls: a stale pending claim is listed and reaped with
// its crate row and its own content; a fresh claim, and ready, removed and
// purged rows are never listed or reaped; content another version references
// is kept.
func TestReaper_StaleClaimsOnly(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "ready-one", "1.0.0", "shared")
	e.publishDigest(t, tenantID, registryID, "gone-one", "1.0.0", "g")
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "gone-one", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	e.publishDigest(t, tenantID, registryID, "purged-one", "1.0.0", "p")
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "purged-one", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "purged-one", "1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}

	// Two claims left pending by crashed publishes: one for a new crate that
	// owns its content, one whose content a ready version also references.
	crash := func(name, version, digest string) {
		t.Helper()
		v := testVersion(t, version)
		v.ContentDigest = digest
		block := make(chan struct{})
		inStore := make(chan struct{})
		go func() {
			_, _, _ = e.store.PublishVersion(ctx, tenantID, registryID, name, v, func(context.Context) error {
				close(inStore)
				<-block
				return errors.New("crashed")
			})
		}()
		<-inStore
		t.Cleanup(func() { close(block) })
	}
	crash("fresh-new", "1.0.0", "fresh")
	crash("stale-new", "1.0.0", "stale")
	crash("stale-shared", "1.0.0", "shared")
	if _, err := e.db.NewRaw("UPDATE cargo_package_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ? AND version = '1.0.0' AND state = 'pending' AND content_digest IN ('stale', 'shared')", registryID).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-15 * time.Minute)
	// The limit is far above any backlog a shared database holds, so stale
	// claims from other registries cannot crowd this registry's out.
	claims, err := e.store.ListStalePending(ctx, cutoff, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	var mine []cargopackage.PendingClaim
	for _, c := range claims {
		if c.RegistryID == registryID {
			mine = append(mine, c)
		}
	}
	if len(mine) != 2 {
		t.Fatalf("stale claims = %+v, want the two stale ones", mine)
	}

	del := &recordingDelete{}
	for _, c := range mine {
		reaped, err := e.store.ReapPending(ctx, c, cutoff, del.fn)
		if err != nil || !reaped {
			t.Fatalf("ReapPending(%s) = %v, %v", c.Name, reaped, err)
		}
		// A second reap of the same claim does nothing.
		if reaped, err := e.store.ReapPending(ctx, c, cutoff, del.fn); err != nil || reaped {
			t.Fatalf("repeated ReapPending(%s) = %v, %v", c.Name, reaped, err)
		}
	}
	if got := del.got(); len(got) != 1 || got[0] != cargopackage.BlobKey(registryID, "stale") {
		t.Fatalf("deleted keys = %v, want only the claim's own object (the shared one stays)", got)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "stale-new"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("the reaped claim's crate row stayed: err = %v", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "fresh-new"); err != nil {
		t.Fatalf("a fresh claim's crate was reaped: %v", err)
	}

	// Ready, removed and purged rows are not reapable, even when handed to
	// ReapPending with a stale-looking claim.
	for _, c := range []struct{ name, state string }{{"ready-one", "ready"}, {"gone-one", "removed"}, {"purged-one", "purged"}} {
		var id string
		if err := e.db.NewRaw("SELECT v.id FROM cargo_package_versions v JOIN cargo_packages p ON p.id = v.package_id WHERE v.registry_id = ? AND p.name = ?", registryID, c.name).Scan(ctx, &id); err != nil {
			t.Fatal(err)
		}
		claim := cargopackage.PendingClaim{ID: id, TenantID: tenantID, RegistryID: registryID, Name: c.name, Version: "1.0.0", Since: time.Now().Add(-24 * time.Hour)}
		if reaped, err := e.store.ReapPending(ctx, claim, time.Now(), del.fn); err != nil || reaped {
			t.Fatalf("ReapPending of a %s row = %v, %v; want false", c.state, reaped, err)
		}
		if got := e.versionStateOf(t, registryID, c.name); got != c.state {
			t.Fatalf("%s row state = %q, want %q", c.name, got, c.state)
		}
	}
	// The same claim handed in under another tenant's id finds nothing.
	otherTenant := e.tenant(t)
	if reaped, err := e.store.ReapPending(ctx, cargopackage.PendingClaim{ID: mine[0].ID, TenantID: otherTenant, RegistryID: registryID}, cutoff, del.fn); err != nil || reaped {
		t.Fatalf("cross-tenant ReapPending = %v, %v", reaped, err)
	}
}

func (e env) versionStateOf(t *testing.T, registryID, name string) string {
	t.Helper()
	var state string
	err := e.db.NewRaw("SELECT v.state FROM cargo_package_versions v JOIN cargo_packages p ON p.id = v.package_id WHERE v.registry_id = ? AND p.name = ?", registryID, name).
		Scan(context.Background(), &state)
	if err != nil {
		t.Fatalf("read state of %s: %v", name, err)
	}
	return state
}

// A publish whose claim the reaper took (together with its crate row) is told
// the claim was lost, not that the crate is missing, and nothing is published.
func TestReaper_PublishAfterReapIsClaimLost(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "slow-crate", testVersion(t, "1.0.0"), func(ctx context.Context) error {
		if _, err := e.db.NewRaw("UPDATE cargo_package_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ?", registryID).Exec(ctx); err != nil {
			return err
		}
		claims, err := e.store.ListStalePending(ctx, time.Now().Add(-15*time.Minute), 1_000_000)
		if err != nil {
			return err
		}
		for _, c := range claims {
			if c.RegistryID == registryID {
				if reaped, err := e.store.ReapPending(ctx, c, time.Now().Add(-15*time.Minute), nil); err != nil || !reaped {
					return errors.New("the claim was not reaped")
				}
			}
		}
		return nil
	})
	if !errors.Is(err, cargopackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "slow-crate"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("a reaped publish left a crate: err = %v", err)
	}
	// The version can be published again.
	e.publish(t, tenantID, registryID, "slow-crate", "1.0.0")
}

// A publish's claim cannot be made while a purge is deciding which content to
// delete: it waits for the delete, then writes its content after it, so the
// purge never deletes content a new claim relies on.
func TestPurge_ClaimWaitsForTheContentDelete(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "left-pad", "1.0.0", "same")
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}

	deleting := make(chan struct{})
	finishDelete := make(chan struct{})
	purged := make(chan error, 1)
	go func() {
		_, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "u", func(context.Context, []string) error {
			close(deleting)
			<-finishDelete
			return nil
		})
		purged <- err
	}()
	<-deleting

	var claimed atomic.Bool
	published := make(chan error, 1)
	go func() {
		v := testVersion(t, "2.0.0")
		v.ContentDigest = "same"
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", v, func(context.Context) error {
			claimed.Store(true)
			return nil
		})
		published <- err
	}()
	time.Sleep(300 * time.Millisecond)
	if claimed.Load() {
		t.Fatal("a claim was made, and its content written, while the purge was deleting content")
	}

	close(finishDelete)
	if err := <-purged; err != nil {
		t.Fatalf("PurgeVersion: %v", err)
	}
	if err := <-published; err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}
	if !claimed.Load() {
		t.Fatal("the publish never wrote its content")
	}
}

// Removal racing publishes of the same crate: whatever the interleaving, no
// version is both served and tombstoned, a removed version is never published
// again, and every publish gets a clean answer.
func TestRemoval_ConcurrentWithPublish(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for round := range 6 {
		name := "race-" + strings.Repeat("x", round+1)
		e.publishDigest(t, tenantID, registryID, name, "1.0.0", "d1")

		var wg sync.WaitGroup
		start := make(chan struct{})
		outcomes := make(chan error, 12)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, name, "1.0.0", "u", "")
			outcomes <- err
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := e.store.RemovePackage(ctx, tenantID, registryID, name, "u", "")
			outcomes <- err
		}()
		for i, v := range []string{"1.0.0", "1.0.0+b", "2.0.0", "2.0.0", "3.0.0"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				pv := testVersion(t, v)
				pv.ContentDigest = "d" + strings.Repeat("z", i)
				_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, name, pv, noop)
				outcomes <- err
			}()
		}
		close(start)
		wg.Wait()
		close(outcomes)
		for err := range outcomes {
			switch {
			case err == nil,
				errors.Is(err, cargopackage.ErrNotFound),
				errors.Is(err, cargopackage.ErrVersionExists),
				errors.Is(err, cargopackage.ErrVersionRemoved),
				errors.Is(err, cargopackage.ErrVersionPending):
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}

		var bad int
		err := e.db.NewRaw(`SELECT count(*) FROM cargo_package_versions v
			JOIN cargo_packages p ON p.id = v.package_id
			WHERE v.registry_id = ? AND p.name = ? AND v.state = 'ready'
			AND EXISTS (SELECT 1 FROM registry_tombstones t WHERE t.registry_id = v.registry_id AND t.ecosystem = 'cargo'
				AND t.name_key = ? AND t.version_key = v.version_key)`, registryID, name, cargopackage.NameKey(name)).Scan(ctx, &bad)
		if err != nil || bad != 0 {
			t.Fatalf("round %d: %d versions are both ready and tombstoned (err %v)", round, bad, err)
		}
		if got := e.versionStateOf(t, registryID, name); got == "pending" {
			t.Fatalf("round %d: a claim was left pending", round)
		}
	}
}

// Purging a registry deletes its crate and version rows (the hook) and leaves
// the tombstones, so a name and version removed or purged there stay refused.
func TestRemoval_RegistryPurgeKeepsTombstones(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishDigest(t, tenantID, registryID, "left-pad", "1.0.0", "a")
	e.publishDigest(t, tenantID, registryID, "left-pad", "2.0.0", "b")
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "2.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}

	hook := cargopackage.NewPurgeHook(e.store)
	if err := hook.PurgeRegistry(ctx, registries.Registry{ID: registryID, TenantID: tenantID, Ecosystem: ecosystem.Cargo}); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	var left int
	if err := e.db.NewRaw("SELECT count(*) FROM cargo_package_versions WHERE registry_id = ?", registryID).Scan(ctx, &left); err != nil || left != 0 {
		t.Fatalf("version rows left = %d, err = %v", left, err)
	}
	if k := e.tombstoneKind(t, tenantID, registryID, "left-pad", "1.0.0"); k != tombstones.KindRemoved {
		t.Fatalf("removed tombstone after the registry purge = %q", k)
	}
	if k := e.tombstoneKind(t, tenantID, registryID, "left-pad", "2.0.0"); k != tombstones.KindPurged {
		t.Fatalf("purged tombstone after the registry purge = %q", k)
	}
}
