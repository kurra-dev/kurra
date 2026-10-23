package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// esc is the GOPROXY-escaped form of a module path.
func esc(t *testing.T, modulePath string) string {
	t.Helper()
	e, err := module.EscapePath(modulePath)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// publishDigest publishes a version whose zip has the given digest.
func (f fixture) publishDigest(t *testing.T, tenantID, registryID, modulePath, version, digest string) {
	t.Helper()
	v := testVersion(version)
	v.ContentDigest = digest
	if _, _, err := f.store.PublishVersion(context.Background(), tenantID, registryID, esc(t, modulePath), v, ok); err != nil {
		t.Fatalf("publish %s %s: %v", modulePath, version, err)
	}
}

func (f fixture) tombstoned(t *testing.T, tenantID, registryID, modulePath, version string) bool {
	t.Helper()
	got, err := f.tombs.IsTombstoned(context.Background(), tenantID, registryID, ecosystem.Go, modulePath, version)
	if err != nil {
		t.Fatalf("IsTombstoned: %v", err)
	}
	return got
}

func (f fixture) tombstoneKind(t *testing.T, tenantID, registryID, modulePath, version string) tombstones.Kind {
	t.Helper()
	page, err := f.tombs.List(context.Background(), tenantID, registryID, tombstones.Filter{Name: modulePath})
	if err != nil {
		t.Fatalf("List tombstones: %v", err)
	}
	key, err := tombstones.CanonicalVersion(ecosystem.Go, version)
	if err != nil {
		t.Fatal(err)
	}
	for _, ts := range page.Records {
		if ts.VersionKey == key {
			return ts.Kind
		}
	}
	return ""
}

// ageRemoval moves the removal of a version back in time.
func (f fixture) ageRemoval(t *testing.T, registryID, version string, d time.Duration) {
	t.Helper()
	_, err := f.db.NewRaw("UPDATE go_module_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE registry_id = ? AND version = ? AND removed_at IS NOT NULL",
		d.Seconds(), registryID, version).Exec(context.Background())
	if err != nil {
		t.Fatalf("age removal: %v", err)
	}
}

func (f fixture) stateOf(t *testing.T, registryID, modulePath, version string) string {
	t.Helper()
	var state string
	err := f.db.NewRaw("SELECT v.state FROM go_module_versions v JOIN go_modules m ON m.id = v.module_id WHERE v.registry_id = ? AND m.escaped_module = ? AND v.version = ?",
		registryID, esc(t, modulePath), version).Scan(context.Background(), &state)
	if err != nil {
		t.Fatalf("read state of %s %s: %v", modulePath, version, err)
	}
	return state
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

// A removal is soft: the version is no longer listed or served, its row and a
// removed tombstone stay, the module keeps its path, and the version can never
// be uploaded again, under any spelling of the version or the letter case of
// the path.
func TestRemoval_SoftRemovesAndTombstonesTheCanonicalKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const mod = "example.com/Acme/Foo"
	escaped := esc(t, mod)

	f.publishDigest(t, f.tenant, f.a, mod, "v1.0.0", "d1")
	f.publishDigest(t, f.tenant, f.a, mod, "v1.1.0", "d2")

	pkg, v, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v1.0.0+meta", "user-1", "bad")
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if pkg.EscapedModule != escaped || v.Version != "v1.0.0" || v.State != gomodpackage.StateRemoved || v.RemovedAt == nil || v.RemovedBy != "user-1" {
		t.Fatalf("removed = %+v of %+v", v, pkg)
	}
	if got := f.stateOf(t, f.a, mod, "v1.0.0"); got != gomodpackage.StateRemoved {
		t.Fatalf("row state = %q, want removed (rows are kept)", got)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, mod, "v1.0.0"); k != tombstones.KindRemoved {
		t.Fatalf("tombstone kind = %q, want removed", k)
	}
	if f.tombstoned(t, f.tenant, f.a, mod, "v1.1.0") {
		t.Fatal("removing one version tombstoned another")
	}

	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, escaped, "v1.0.0"); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("GetVersion of the removed version: err = %v, want ErrNotFound", err)
	}
	_, listed, err := f.store.ListVersions(ctx, f.tenant, f.a, escaped)
	if err != nil || len(listed) != 1 || listed[0].Version != "v1.1.0" {
		t.Fatalf("ListVersions = %+v, %v; want only v1.1.0", listed, err)
	}

	// No spelling can be uploaded again, and the refusal writes nothing.
	for _, path := range []string{mod, "example.com/acme/foo", "example.com/ACME/FOO"} {
		for _, version := range []string{"v1.0.0", "v1.0.0+other"} {
			called := false
			vv := testVersion(version)
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, esc(t, path), vv, func(context.Context) error { called = true; return nil })
			if called || !errors.Is(err, gomodpackage.ErrVersionRemoved) {
				t.Fatalf("upload %s %s: err = %v, store called = %v; want ErrVersionRemoved without a write", path, version, err, called)
			}
		}
	}
	// A refused upload under another spelling leaves no module row behind.
	var spare int
	if err := f.db.NewRaw("SELECT count(*) FROM go_modules WHERE registry_id = ? AND escaped_module = ?", f.a, esc(t, "example.com/acme/foo")).Scan(ctx, &spare); err != nil || spare != 0 {
		t.Fatalf("a refused upload left %d module rows (err %v)", spare, err)
	}

	// A removed version is not removed twice, and unknown input is not found.
	for _, c := range []struct{ module, version string }{
		{escaped, "v1.0.0"}, {escaped, "v9.9.9"}, {escaped, "1.0.0"}, {escaped, "not a version"},
		{esc(t, "example.com/acme/foo"), "v1.1.0"}, // another letter case is another module
	} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, c.module, c.version, "user-1", ""); !errors.Is(err, gomodpackage.ErrNotFound) {
			t.Fatalf("RemoveVersion(%s, %s): err = %v, want ErrNotFound", c.module, c.version, err)
		}
	}

	// Removing the module removes what is left, keeps its row and a new
	// version uploads.
	_, gone, err := f.store.RemovePackage(ctx, f.tenant, f.a, escaped, "user-1", "bad")
	if err != nil || len(gone) != 1 || gone[0].Version != "v1.1.0" {
		t.Fatalf("RemovePackage = %+v, %v; want v1.1.0", gone, err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, escaped, "user-1", ""); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, escaped); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("ListVersions of a module with nothing ready: err = %v, want ErrNotFound", err)
	}
	f.publishDigest(t, f.tenant, f.a, mod, "v1.2.0", "d3")
}

// Removal, restore and purge find nothing in another tenant's registry, and
// leave another registry's module of the same path alone.
func TestRemoval_TenantAndRegistryScope(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()
	escaped := esc(t, modFoo)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "d1")
	f.publishDigest(t, f.tenant, f.b, modFoo, "v1.0.0", "d1")
	other.publishDigest(t, other.tenant, other.a, modFoo, "v1.0.0", "d1")

	if _, _, err := f.store.RemoveVersion(ctx, other.tenant, f.a, escaped, "v1.0.0", "x", ""); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemoveVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemovePackage(ctx, other.tenant, f.a, escaped, "x", ""); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemovePackage: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, other.tenant, f.a, escaped, "v1.0.0", time.Now()); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("cross-tenant RestoreVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, other.tenant, f.a, escaped, "v1.0.0", "x", nil); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("cross-tenant PurgeVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.PurgePackage(ctx, other.tenant, f.a, escaped, "x", nil); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("cross-tenant PurgePackage: err = %v, want ErrNotFound", err)
	}
	if got := f.stateOf(t, f.a, modFoo, "v1.0.0"); got != gomodpackage.StateReady {
		t.Fatalf("a refused cross-tenant call changed the row: state = %q", got)
	}

	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", "x", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fx  fixture
		reg string
	}{{f, f.b}, {other, other.a}} {
		if _, err := c.fx.store.GetVersion(ctx, c.fx.tenant, c.reg, escaped, "v1.0.0"); err != nil {
			t.Fatalf("a removal in one registry changed another: %v", err)
		}
		if c.fx.tombstoned(t, c.fx.tenant, c.reg, modFoo, "v1.0.0") {
			t.Fatal("a removal in one registry tombstoned another")
		}
	}
}

// Restore works inside the registry's retention window and clears the removed
// tombstone; outside the window, for a purged or a published version it is
// refused and changes nothing.
func TestRestore_WindowAndTombstone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	escaped := esc(t, modFoo)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "d1")
	f.publishDigest(t, f.tenant, f.a, modFoo, "v2.0.0", "d2")
	cutoff := registries.RestoreCutoff(30, time.Now())

	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", cutoff); !errors.Is(err, gomodpackage.ErrNotRemoved) {
		t.Fatalf("restore of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, escaped, "v9.9.9", cutoff); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v, want ErrNotFound", err)
	}

	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	_, v, err := f.store.RestoreVersion(ctx, f.tenant, f.a, escaped, "v1.0.0+meta", cutoff)
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if v.State != gomodpackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" {
		t.Fatalf("restored = %+v, want ready with no removal data", v)
	}
	if f.tombstoned(t, f.tenant, f.a, modFoo, "v1.0.0") {
		t.Fatal("the removed tombstone survived the restore")
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, escaped, "v1.0.0"); err != nil {
		t.Fatalf("GetVersion after the restore: %v", err)
	}
	// The restored version holds its place: it exists again.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, escaped, testVersion("v1.0.0"), ok); !errors.Is(err, gomodpackage.ErrVersionExists) {
		t.Fatalf("upload over the restored version: err = %v, want ErrVersionExists", err)
	}

	// Past the retention period.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	f.ageRemoval(t, f.a, "v1.0.0", 31*24*time.Hour)
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", cutoff); !errors.Is(err, gomodpackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: err = %v, want ErrRetentionEnded", err)
	}
	if !f.tombstoned(t, f.tenant, f.a, modFoo, "v1.0.0") {
		t.Fatal("a refused restore cleared the tombstone")
	}
	if got := f.stateOf(t, f.a, modFoo, "v1.0.0"); got != gomodpackage.StateRemoved {
		t.Fatalf("a refused restore changed the state to %q", got)
	}

	// A purged version cannot be restored, even within the window.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v2.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, escaped, "v2.0.0", "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, escaped, "v2.0.0", cutoff); !errors.Is(err, gomodpackage.ErrPurged) {
		t.Fatalf("restore after purge: err = %v, want ErrPurged", err)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, modFoo, "v2.0.0"); k != tombstones.KindPurged {
		t.Fatalf("tombstone kind = %q, want purged", k)
	}
}

// Tombstones are keyed on the case-folded path, so two modules whose paths
// differ only in letter case share one. Restoring one of them must not lift
// the tombstone the other's removal still needs.
func TestRestore_KeepsTheTombstoneOfAnotherLetterCase(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const upper, lower = "example.com/Acme/Foo", "example.com/acme/foo"

	f.publishDigest(t, f.tenant, f.a, upper, "v1.0.0", "d1")
	f.publishDigest(t, f.tenant, f.a, lower, "v1.0.0", "d2")
	// The second module's upload is a different module, not a tombstone hit,
	// because nothing is removed yet.
	cutoff := registries.RestoreCutoff(30, time.Now())
	for _, p := range []string{upper, lower} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, esc(t, p), "v1.0.0", "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, esc(t, upper), "v1.0.0", cutoff); err != nil {
		t.Fatal(err)
	}
	if !f.tombstoned(t, f.tenant, f.a, lower, "v1.0.0") {
		t.Fatal("restoring one letter case lifted the tombstone the other still needs")
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, esc(t, lower), "v1.0.0", cutoff); err != nil {
		t.Fatal(err)
	}
	if f.tombstoned(t, f.tenant, f.a, lower, "v1.0.0") {
		t.Fatal("the tombstone survived the last restore")
	}
}

// Purge deletes only the content no live version references, keeps a
// permanent purged tombstone, needs the version removed first, and is
// repeatable: a failed delete is retried by calling it again.
func TestPurge_DeletesUnreferencedContentAndKeepsTheTombstone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	foo, bar := esc(t, modFoo), esc(t, modBar)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "own")
	f.publishDigest(t, f.tenant, f.a, modFoo, "v2.0.0", "shared")
	f.publishDigest(t, f.tenant, f.a, modBar, "v1.0.0", "shared") // identical bytes in another module

	del := &recordingDelete{}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "user-1", del.fn); !errors.Is(err, gomodpackage.ErrNotRemoved) {
		t.Fatalf("purge of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v9.9.9", "user-1", del.fn); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("purge of an unknown version: err = %v, want ErrNotFound", err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("a refused purge deleted %v", del.got())
	}

	for _, v := range []string{"v1.0.0", "v2.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, foo, v, "user-1", ""); err != nil {
			t.Fatal(err)
		}
	}
	// A failing delete leaves the version purged and the call repeatable.
	del.fail = errors.New("storage down")
	_, v, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "user-1", del.fn)
	if err == nil || v.State != gomodpackage.StatePurged {
		t.Fatalf("PurgeVersion with a failing delete = %+v, %v; want a purged version and the error", v, err)
	}
	del.fail = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "user-1", del.fn); err != nil {
		t.Fatalf("repeated PurgeVersion: %v", err)
	}
	own := gomodpackage.BlobKey(f.a, "own")
	if got := del.got(); len(got) != 2 || got[0] != own || got[1] != own {
		t.Fatalf("deleted keys = %v, want the version's own object twice (failed, then repeated)", got)
	}

	// The shared content stays while bar v1.0.0 still references it.
	del = &recordingDelete{}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v2.0.0", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("purge deleted %v, which another version still references", del.got())
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, bar, "v1.0.0", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	// A removed (not yet purged) version still references its content.
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v2.0.0", "user-1", del.fn); err != nil || len(del.got()) != 0 {
		t.Fatalf("repeat purge deleted %v, err = %v; bar's removed version still references it", del.got(), err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, bar, "v1.0.0", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if got := del.got(); len(got) != 1 || got[0] != gomodpackage.BlobKey(f.a, "shared") {
		t.Fatalf("deleted keys = %v, want the shared object once its last reference is purged", got)
	}

	for _, c := range []struct{ module, version string }{{modFoo, "v1.0.0"}, {modFoo, "v2.0.0"}, {modBar, "v1.0.0"}} {
		if k := f.tombstoneKind(t, f.tenant, f.a, c.module, c.version); k != tombstones.KindPurged {
			t.Fatalf("tombstone of %s %s = %q, want purged", c.module, c.version, k)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, esc(t, c.module), testVersion(c.version), ok); !errors.Is(err, gomodpackage.ErrVersionRemoved) {
			t.Fatalf("upload of purged %s %s: err = %v, want ErrVersionRemoved", c.module, c.version, err)
		}
	}
}

// PurgePackage purges every removed version, refuses while one is still
// published, and leaves other modules alone.
func TestPurgePackage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	foo := esc(t, modFoo)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "a")
	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.1.0", "b")
	f.publishDigest(t, f.tenant, f.a, modBar, "v1.0.0", "c")
	del := &recordingDelete{}

	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, foo, "u", del.fn); !errors.Is(err, gomodpackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage of a published module: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, foo, "u", del.fn); !errors.Is(err, gomodpackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage with one version still published: err = %v, want ErrNotRemoved", err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("a refused PurgePackage deleted %v", del.got())
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, foo, "u", ""); err != nil {
		t.Fatal(err)
	}
	_, purged, err := f.store.PurgePackage(ctx, f.tenant, f.a, foo, "u", del.fn)
	if err != nil || len(purged) != 2 {
		t.Fatalf("PurgePackage = %+v, %v; want both versions", purged, err)
	}
	if got := del.got(); len(got) != 2 {
		t.Fatalf("deleted keys = %v, want both objects", got)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, esc(t, "example.com/acme/nothing"), "u", del.fn); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("PurgePackage of an unknown module: err = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, esc(t, modBar), "v1.0.0"); err != nil {
		t.Fatalf("another module was touched: %v", err)
	}
}

// The ever-hosted release check: a module path is purged when every version of
// it, in every registry of the tenant and in any letter case, is purged.
func TestAllVersionsPurged(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()

	check := func(tenant, path string, want bool) {
		t.Helper()
		got, err := f.store.AllVersionsPurged(ctx, tenant, path)
		if err != nil || got != want {
			t.Fatalf("AllVersionsPurged(%s) = %v, %v; want %v", path, got, err, want)
		}
	}
	check(f.tenant, modFoo, true) // nothing hosted
	f.publishDigest(t, f.tenant, f.a, "example.com/Acme/Foo", "v1.0.0", "a")
	f.publishDigest(t, f.tenant, f.b, modFoo, "v1.0.0", "a")
	other.publishDigest(t, other.tenant, other.a, modFoo, "v1.0.0", "a")
	check(f.tenant, modFoo, false)

	for _, c := range []struct{ reg, path string }{{f.a, "example.com/Acme/Foo"}, {f.b, modFoo}} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, c.reg, esc(t, c.path), "v1.0.0", "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	check(f.tenant, "example.com/ACME/foo", false) // removed is not purged
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, esc(t, "example.com/Acme/Foo"), "v1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(f.tenant, modFoo, false) // registry b's is not
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, esc(t, modFoo), "v1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(f.tenant, modFoo, true)
	check(other.tenant, modFoo, false) // another tenant's record is its own
}

// crash starts an upload that never finishes: its claim stays pending until
// the test ends.
func (f fixture) crash(t *testing.T, registryID, modulePath, version, digest string) {
	t.Helper()
	v := testVersion(version)
	v.ContentDigest = digest
	block := make(chan struct{})
	inStore := make(chan struct{})
	go func() {
		_, _, _ = f.store.PublishVersion(context.Background(), f.tenant, registryID, esc(t, modulePath), v, func(context.Context) error {
			close(inStore)
			<-block
			return errors.New("crashed")
		})
	}()
	<-inStore
	t.Cleanup(func() { close(block) })
}

// The reaper's store calls: a stale pending claim is listed and reaped with
// its module row and its own content; a fresh claim, and ready, removed and
// purged rows are never listed or reaped; content another version references
// is kept.
func TestReaper_StaleClaimsOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "example.com/ready", "v1.0.0", "shared")
	f.publishDigest(t, f.tenant, f.a, "example.com/gone", "v1.0.0", "g")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, esc(t, "example.com/gone"), "v1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	f.publishDigest(t, f.tenant, f.a, "example.com/purged", "v1.0.0", "p")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, esc(t, "example.com/purged"), "v1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, esc(t, "example.com/purged"), "v1.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}

	f.crash(t, f.a, "example.com/fresh", "v1.0.0", "fresh")
	f.crash(t, f.a, "example.com/stale", "v1.0.0", "stale")
	f.crash(t, f.a, "example.com/stale-shared", "v1.0.0", "shared")
	if _, err := f.db.NewRaw("UPDATE go_module_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ? AND state = 'pending' AND content_digest IN ('stale', 'shared')", f.a).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-15 * time.Minute)
	claims, err := f.store.ListStalePending(ctx, cutoff, 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []gomodpackage.PendingClaim
	for _, c := range claims {
		if c.RegistryID == f.a {
			mine = append(mine, c)
		}
	}
	if len(mine) != 2 {
		t.Fatalf("stale claims = %+v, want the two stale ones", mine)
	}

	del := &recordingDelete{}
	for _, c := range mine {
		reaped, err := f.store.ReapPending(ctx, c, cutoff, del.fn)
		if err != nil || !reaped {
			t.Fatalf("ReapPending(%s) = %v, %v", c.EscapedModule, reaped, err)
		}
		// A second reap of the same claim does nothing.
		if reaped, err := f.store.ReapPending(ctx, c, cutoff, del.fn); err != nil || reaped {
			t.Fatalf("repeated ReapPending(%s) = %v, %v", c.EscapedModule, reaped, err)
		}
	}
	if got := del.got(); len(got) != 1 || got[0] != gomodpackage.BlobKey(f.a, "stale") {
		t.Fatalf("deleted keys = %v, want only the claim's own object (the shared one stays)", got)
	}
	var rows int
	if err := f.db.NewRaw("SELECT count(*) FROM go_modules WHERE registry_id = ? AND escaped_module = 'example.com/stale'", f.a).Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("the reaped claim's module row stayed: rows = %d, err = %v", rows, err)
	}
	if err := f.db.NewRaw("SELECT count(*) FROM go_modules WHERE registry_id = ? AND escaped_module = 'example.com/fresh'", f.a).Scan(ctx, &rows); err != nil || rows != 1 {
		t.Fatalf("a fresh claim's module was reaped: rows = %d, err = %v", rows, err)
	}

	// Ready, removed and purged rows are not reapable, even when handed to
	// ReapPending with a stale-looking claim.
	for _, c := range []struct{ module, state string }{{"example.com/ready", "ready"}, {"example.com/gone", "removed"}, {"example.com/purged", "purged"}} {
		var id string
		if err := f.db.NewRaw("SELECT v.id FROM go_module_versions v JOIN go_modules m ON m.id = v.module_id WHERE v.registry_id = ? AND m.escaped_module = ?", f.a, c.module).Scan(ctx, &id); err != nil {
			t.Fatal(err)
		}
		claim := gomodpackage.PendingClaim{ID: id, TenantID: f.tenant, RegistryID: f.a, EscapedModule: c.module, Version: "v1.0.0", Since: time.Now().Add(-24 * time.Hour)}
		if reaped, err := f.store.ReapPending(ctx, claim, time.Now(), del.fn); err != nil || reaped {
			t.Fatalf("ReapPending of a %s row = %v, %v; want false", c.state, reaped, err)
		}
		if got := f.stateOf(t, f.a, c.module, "v1.0.0"); got != c.state {
			t.Fatalf("%s row state = %q, want %q", c.module, got, c.state)
		}
	}
	// The same claim handed in under another tenant's id finds nothing.
	other := newFixture(t)
	if reaped, err := f.store.ReapPending(ctx, gomodpackage.PendingClaim{ID: mine[0].ID, TenantID: other.tenant, RegistryID: f.a}, cutoff, del.fn); err != nil || reaped {
		t.Fatalf("cross-tenant ReapPending = %v, %v", reaped, err)
	}
}

// An upload whose claim the reaper took (together with its module row) is told
// the claim was lost, not that the module is missing, and nothing is
// published.
func TestReaper_UploadAfterReapIsClaimLost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	slow := esc(t, "example.com/slow")

	_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, slow, testVersion("v1.0.0"), func(ctx context.Context) error {
		if _, err := f.db.NewRaw("UPDATE go_module_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ?", f.a).Exec(ctx); err != nil {
			return err
		}
		claims, err := f.store.ListStalePending(ctx, time.Now().Add(-15*time.Minute), 100)
		if err != nil {
			return err
		}
		for _, c := range claims {
			if c.RegistryID == f.a {
				if reaped, err := f.store.ReapPending(ctx, c, time.Now().Add(-15*time.Minute), nil); err != nil || !reaped {
					return errors.New("the claim was not reaped")
				}
			}
		}
		return nil
	})
	if !errors.Is(err, gomodpackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, slow); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("a reaped upload left a module: err = %v", err)
	}
	// The version can be uploaded again.
	f.publishDigest(t, f.tenant, f.a, "example.com/slow", "v1.0.0", "d")
}

// An upload's claim cannot be made while a purge is deciding which content to
// delete: it waits for the delete, then writes its content after it, so the
// purge never deletes content a new claim relies on.
func TestPurge_ClaimWaitsForTheContentDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	foo := esc(t, modFoo)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "same")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "u", ""); err != nil {
		t.Fatal(err)
	}

	deleting := make(chan struct{})
	finishDelete := make(chan struct{})
	purged := make(chan error, 1)
	go func() {
		_, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v1.0.0", "u", func(context.Context, []string) error {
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
		v := testVersion("v2.0.0")
		v.ContentDigest = "same"
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, foo, v, func(context.Context) error {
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
		t.Fatal("the upload never wrote its content")
	}
}

// Removal racing uploads of the same module: whatever the interleaving, no
// version is both served and tombstoned, a removed version is never uploaded
// again, and every upload gets a clean answer.
func TestRemoval_ConcurrentWithUpload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	for round := range 6 {
		path := "example.com/race" + strings.Repeat("x", round+1)
		escaped := esc(t, path)
		f.publishDigest(t, f.tenant, f.a, path, "v1.0.0", "d1")

		var wg sync.WaitGroup
		start := make(chan struct{})
		outcomes := make(chan error, 12)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, escaped, "v1.0.0", "u", "")
			outcomes <- err
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, escaped, "u", "")
			outcomes <- err
		}()
		for i, v := range []string{"v1.0.0", "v1.0.0+meta", "v2.0.0", "v2.0.0", "v3.0.0"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				pv := testVersion(v)
				pv.ContentDigest = "d" + strings.Repeat("z", i)
				_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, escaped, pv, ok)
				outcomes <- err
			}()
		}
		close(start)
		wg.Wait()
		close(outcomes)
		for err := range outcomes {
			switch {
			case err == nil,
				errors.Is(err, gomodpackage.ErrNotFound),
				errors.Is(err, gomodpackage.ErrVersionExists),
				errors.Is(err, gomodpackage.ErrVersionRemoved),
				errors.Is(err, gomodpackage.ErrVersionPending):
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}

		var bad int
		err := f.db.NewRaw(`SELECT count(*) FROM go_module_versions v
			JOIN go_modules m ON m.id = v.module_id
			WHERE v.registry_id = ? AND m.escaped_module = ? AND v.state = 'ready'
			AND EXISTS (SELECT 1 FROM registry_tombstones t WHERE t.registry_id = v.registry_id AND t.ecosystem = 'go'
				AND t.name_key = ? AND t.version_key = v.version_key)`, f.a, escaped, path).Scan(ctx, &bad)
		if err != nil || bad != 0 {
			t.Fatalf("round %d: %d versions are both ready and tombstoned (err %v)", round, bad, err)
		}
		var pending int
		if err := f.db.NewRaw("SELECT count(*) FROM go_module_versions WHERE registry_id = ? AND state = 'pending'", f.a).Scan(ctx, &pending); err != nil || pending != 0 {
			t.Fatalf("round %d: %d claims were left pending (err %v)", round, pending, err)
		}
	}
}

// Purging a registry deletes its module and version rows (the hook) and leaves
// the tombstones, so a module path and version removed or purged there stay
// refused.
func TestRemoval_RegistryPurgeKeepsTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	foo := esc(t, modFoo)

	f.publishDigest(t, f.tenant, f.a, modFoo, "v1.0.0", "a")
	f.publishDigest(t, f.tenant, f.a, modFoo, "v2.0.0", "b")
	for _, v := range []string{"v1.0.0", "v2.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, foo, v, "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, foo, "v2.0.0", "u", nil); err != nil {
		t.Fatal(err)
	}

	hook := gomodpackage.NewPurgeHook(f.store)
	if err := hook.PurgeRegistry(ctx, registries.Registry{ID: f.a, TenantID: f.tenant, Ecosystem: ecosystem.Go}); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	var left int
	if err := f.db.NewRaw("SELECT count(*) FROM go_module_versions WHERE registry_id = ?", f.a).Scan(ctx, &left); err != nil || left != 0 {
		t.Fatalf("version rows left = %d, err = %v", left, err)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, modFoo, "v1.0.0"); k != tombstones.KindRemoved {
		t.Fatalf("removed tombstone after the registry purge = %q", k)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, modFoo, "v2.0.0"); k != tombstones.KindPurged {
		t.Fatalf("purged tombstone after the registry purge = %q", k)
	}
}
