package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// publishDigest publishes a version whose .gem has the given digest.
func (f fixture) publishDigest(t *testing.T, tenantID, registryID, name, version, platform, digest string) {
	t.Helper()
	v := testVersion(version, platform)
	v.ContentDigest = digest
	if _, _, err := f.store.PublishVersion(context.Background(), tenantID, registryID, name, v, ok); err != nil {
		t.Fatalf("publish %s %s %s: %v", name, version, platform, err)
	}
}

func (f fixture) tombstoned(t *testing.T, tenantID, registryID, name, version, platform string) bool {
	t.Helper()
	got, err := f.tombs.IsTombstoned(context.Background(), tenantID, registryID, ecosystem.RubyGems, name, rubygemspackage.TombstoneVersion(version, platform))
	if err != nil {
		t.Fatalf("IsTombstoned: %v", err)
	}
	return got
}

func (f fixture) tombstoneKind(t *testing.T, tenantID, registryID, name, version, platform string) tombstones.Kind {
	t.Helper()
	page, err := f.tombs.List(context.Background(), tenantID, registryID, tombstones.Filter{Name: name})
	if err != nil {
		t.Fatalf("List tombstones: %v", err)
	}
	key, err := tombstones.CanonicalVersion(ecosystem.RubyGems, rubygemspackage.TombstoneVersion(version, platform))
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
	_, err := f.db.NewRaw("UPDATE rubygems_package_versions SET removed_at = removed_at - make_interval(secs => ?) WHERE registry_id = ? AND version = ? AND removed_at IS NOT NULL",
		d.Seconds(), registryID, version).Exec(context.Background())
	if err != nil {
		t.Fatalf("age removal: %v", err)
	}
}

func (f fixture) stateOf(t *testing.T, registryID, name, version, platform string) string {
	t.Helper()
	var state string
	err := f.db.NewRaw("SELECT v.state FROM rubygems_package_versions v JOIN rubygems_packages p ON p.id = v.package_id WHERE v.registry_id = ? AND p.name_key = ? AND v.version = ? AND v.platform = ?",
		registryID, rubygemspackage.NameKey(name), version, rubygemspackage.NormalizePlatform(platform)).Scan(context.Background(), &state)
	if err != nil {
		t.Fatalf("read state of %s %s: %v", name, version, err)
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

// A removal is soft: the version stays listed (as removed) but is no longer
// served, its row and a removed tombstone stay, the gem keeps its name, and the
// version can never be pushed again, in any spelling of the gem name or the
// version. Another platform of the same version is a separate gem.
func TestRemoval_SoftRemovesAndTombstonesTheCanonicalKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "My_Gem", "1.0", "ruby", "d1")
	f.publishDigest(t, f.tenant, f.a, "My_Gem", "1.0", "java", "d1j")
	f.publishDigest(t, f.tenant, f.a, "My_Gem", "2.0.0", "ruby", "d2")

	// Another spelling of the name and of the version finds the same row.
	pkg, v, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "MY_GEM", "1.0.0", "", "user-1", "bad")
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if pkg.Name != "My_Gem" || v.Version != "1.0" || v.State != rubygemspackage.StateRemoved || v.RemovedAt == nil || v.RemovedBy != "user-1" {
		t.Fatalf("removed = %+v of %+v", v, pkg)
	}
	if got := f.stateOf(t, f.a, "my_gem", "1.0", "ruby"); got != rubygemspackage.StateRemoved {
		t.Fatalf("row state = %q, want removed (rows are kept)", got)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, "my_gem", "1.0.0", "ruby"); k != tombstones.KindRemoved {
		t.Fatalf("tombstone kind = %q, want removed", k)
	}
	// The java platform of the same version is untouched.
	if f.tombstoned(t, f.tenant, f.a, "my_gem", "1.0", "java") {
		t.Fatal("removing the ruby platform tombstoned the java platform")
	}
	if got := f.stateOf(t, f.a, "my_gem", "1.0", "java"); got != rubygemspackage.StateReady {
		t.Fatalf("java row state = %q, want ready", got)
	}

	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "My_Gem-1.0.gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("GetByFilename of the removed version: err = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "My_Gem-1.0-java.gem"); err != nil {
		t.Fatalf("the java platform stopped being served: %v", err)
	}
	_, listed, err := f.store.ListVersions(ctx, f.tenant, f.a, "my_gem")
	if err != nil || len(listed) != 3 {
		t.Fatalf("ListVersions = %+v, %v; want all three versions", listed, err)
	}
	removed := 0
	for _, l := range listed {
		if l.Removed() {
			removed++
		}
	}
	if removed != 1 {
		t.Fatalf("%d listed versions removed, want 1", removed)
	}

	// No spelling can be pushed again, and the refusal writes nothing.
	for _, name := range []string{"My_Gem", "my_gem", "MY_GEM"} {
		for _, version := range []string{"1.0", "1.0.0", "1.0.0.0"} {
			called := false
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, name, testVersion(version, "ruby"), func(context.Context) error { called = true; return nil })
			if called || (!errors.Is(err, rubygemspackage.ErrVersionRemoved) && !errors.Is(err, rubygemspackage.ErrNameTaken)) {
				t.Fatalf("push %s %s: err = %v, store called = %v; want a refusal without a write", name, version, err, called)
			}
			if name == "My_Gem" && !errors.Is(err, rubygemspackage.ErrVersionRemoved) {
				t.Fatalf("push %s %s: err = %v, want ErrVersionRemoved", name, version, err)
			}
		}
	}
	// A removed version is not removed twice, and unknown input is not found.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "my_gem", "1.0", "", "user-1", ""); !errors.Is(err, rubygemspackage.ErrRemoved) {
		t.Fatalf("second removal: err = %v, want ErrRemoved", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "my_gem", "9.9.9", "", "user-1", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of an unknown version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "my_gem", "not a version", "", "user-1", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of a malformed version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "my_gem", "1.0", "x86_64-linux", "user-1", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("removal of a platform never pushed: err = %v, want ErrNotFound", err)
	}

	// Removing the gem removes what is left on every platform, keeps its row,
	// and a new version pushes.
	_, gone, err := f.store.RemovePackage(ctx, f.tenant, f.a, "MY_GEM", "user-1", "bad")
	if err != nil || len(gone) != 2 {
		t.Fatalf("RemovePackage = %+v, %v; want java 1.0 and 2.0.0", gone, err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, "my_gem", "user-1", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	f.publishDigest(t, f.tenant, f.a, "My_Gem", "3.0.0", "ruby", "d3")
}

// Removal, restore and purge find nothing in another tenant's registry, and
// leave another registry's gem of the same name alone.
func TestRemoval_TenantAndRegistryScope(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "d1")
	f.publishDigest(t, f.tenant, f.b, "left-pad", "1.0.0", "ruby", "d1")
	other.publishDigest(t, other.tenant, other.a, "left-pad", "1.0.0", "ruby", "d1")

	// The other tenant's id with this tenant's registry finds nothing.
	if _, _, err := f.store.RemoveVersion(ctx, other.tenant, f.a, "left-pad", "1.0.0", "", "x", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemoveVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemovePackage(ctx, other.tenant, f.a, "left-pad", "x", ""); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("cross-tenant RemovePackage: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, other.tenant, f.a, "left-pad", "1.0.0", "", time.Now()); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("cross-tenant RestoreVersion: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, other.tenant, f.a, "left-pad", "1.0.0", "", "x", nil); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("cross-tenant PurgeVersion: err = %v, want ErrNotFound", err)
	}

	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "x", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fx  fixture
		reg string
	}{{f, f.b}, {other, other.a}} {
		if _, err := c.fx.store.GetByFilename(ctx, c.fx.tenant, c.reg, "left-pad-1.0.0.gem"); err != nil {
			t.Fatalf("a removal in one registry changed another: %v", err)
		}
		if c.fx.tombstoned(t, c.fx.tenant, c.reg, "left-pad", "1.0.0", "ruby") {
			t.Fatal("a removal in one registry tombstoned another")
		}
	}
}

// Restore works inside the registry's retention window and clears the removed
// tombstone; outside the window, for a purged or a published version it is
// refused and changes nothing. A platform is restored on its own.
func TestRestore_WindowTombstoneAndPlatform(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "d1")
	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "java", "d1j")
	f.publishDigest(t, f.tenant, f.a, "left-pad", "2.0.0", "ruby", "d2")
	cutoff := registries.RestoreCutoff(30, time.Now())

	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", cutoff); !errors.Is(err, rubygemspackage.ErrNotRemoved) {
		t.Fatalf("restore of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "left-pad", "9.9.9", "", cutoff); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v, want ErrNotFound", err)
	}

	for _, p := range []string{"ruby", "java"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", p, "user-1", ""); err != nil {
			t.Fatal(err)
		}
	}
	_, v, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "left-pad", "1.0", "java", cutoff)
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if v.State != rubygemspackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" || v.Platform != "java" {
		t.Fatalf("restored = %+v, want the java version ready with no removal data", v)
	}
	if f.tombstoned(t, f.tenant, f.a, "left-pad", "1.0.0", "java") {
		t.Fatal("the removed tombstone survived the restore")
	}
	if !f.tombstoned(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby") {
		t.Fatal("restoring java cleared the ruby tombstone")
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "left-pad-1.0.0-java.gem"); err != nil {
		t.Fatalf("GetByFilename after the restore: %v", err)
	}
	// The restored version holds its place: it exists again.
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "left-pad", testVersion("1.0.0", "java"), ok); !errors.Is(err, rubygemspackage.ErrVersionExists) {
		t.Fatalf("push over the restored version: err = %v, want ErrVersionExists", err)
	}

	// Past the retention period.
	f.ageRemoval(t, f.a, "1.0.0", 31*24*time.Hour)
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "ruby", cutoff); !errors.Is(err, rubygemspackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: err = %v, want ErrRetentionEnded", err)
	}
	if !f.tombstoned(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby") {
		t.Fatal("a refused restore cleared the tombstone")
	}

	// A purged version cannot be restored, even within the window.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", cutoff); !errors.Is(err, rubygemspackage.ErrPurged) {
		t.Fatalf("restore after purge: err = %v, want ErrPurged", err)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, "left-pad", "2.0.0", "ruby"); k != tombstones.KindPurged {
		t.Fatalf("tombstone kind = %q, want purged", k)
	}
}

// Purge deletes only the content no live version references, keeps a
// permanent purged tombstone, needs the version removed first, and is
// repeatable: a failed delete is retried by calling it again.
func TestPurge_DeletesUnreferencedContentAndKeepsTheTombstone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "own")
	f.publishDigest(t, f.tenant, f.a, "left-pad", "2.0.0", "ruby", "shared")
	f.publishDigest(t, f.tenant, f.a, "right-pad", "1.0.0", "ruby", "shared") // identical bytes in another gem

	del := &recordingDelete{}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "user-1", del.fn); !errors.Is(err, rubygemspackage.ErrNotRemoved) {
		t.Fatalf("purge of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "9.9.9", "", "user-1", del.fn); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("purge of an unknown version: err = %v, want ErrNotFound", err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("a refused purge deleted %v", del.got())
	}

	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", v, "", "user-1", ""); err != nil {
			t.Fatal(err)
		}
	}
	// A failing delete leaves the version purged and the call repeatable.
	del.fail = errors.New("storage down")
	pkg, v, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "user-1", del.fn)
	if err == nil || v.State != rubygemspackage.StatePurged || pkg.Name != "left-pad" {
		t.Fatalf("PurgeVersion with a failing delete = %+v, %v; want a purged version and the error", v, err)
	}
	del.fail = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "user-1", del.fn); err != nil {
		t.Fatalf("repeated PurgeVersion: %v", err)
	}
	own := rubygemspackage.BlobKey(f.a, "own")
	if got := del.got(); len(got) != 2 || got[0] != own || got[1] != own {
		t.Fatalf("deleted keys = %v, want the version's own object twice (failed, then repeated)", got)
	}

	// The shared content stays while right-pad 1.0.0 still references it.
	del = &recordingDelete{}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if len(del.got()) != 0 {
		t.Fatalf("purge deleted %v, which another version still references", del.got())
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "right-pad", "1.0.0", "", "user-1", ""); err != nil {
		t.Fatal(err)
	}
	// A removed (not yet purged) version still references its content.
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", "user-1", del.fn); err != nil || len(del.got()) != 0 {
		t.Fatalf("repeat purge deleted %v, err = %v; right-pad's removed version still references it", del.got(), err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "right-pad", "1.0.0", "", "user-1", del.fn); err != nil {
		t.Fatal(err)
	}
	if got := del.got(); len(got) != 1 || got[0] != rubygemspackage.BlobKey(f.a, "shared") {
		t.Fatalf("deleted keys = %v, want the shared object once its last reference is purged", got)
	}

	for _, c := range []struct{ name, version string }{{"left-pad", "1.0.0"}, {"left-pad", "2.0.0"}, {"right-pad", "1.0.0"}} {
		if k := f.tombstoneKind(t, f.tenant, f.a, c.name, c.version, "ruby"); k != tombstones.KindPurged {
			t.Fatalf("tombstone of %s %s = %q, want purged", c.name, c.version, k)
		}
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, c.name, testVersion(c.version, "ruby"), ok); !errors.Is(err, rubygemspackage.ErrVersionRemoved) {
			t.Fatalf("push of purged %s %s: err = %v, want ErrVersionRemoved", c.name, c.version, err)
		}
	}
}

// PurgePackage purges every removed version, refuses while one is still
// published, and leaves other gems alone.
func TestPurgePackage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "a")
	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "java", "b")
	f.publishDigest(t, f.tenant, f.a, "other", "1.0.0", "ruby", "c")
	del := &recordingDelete{}

	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, "left-pad", "u", del.fn); !errors.Is(err, rubygemspackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage of a published gem: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, "left-pad", "u", del.fn); !errors.Is(err, rubygemspackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage with one platform still published: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, "left-pad", "u", ""); err != nil {
		t.Fatal(err)
	}
	_, purged, err := f.store.PurgePackage(ctx, f.tenant, f.a, "left-pad", "u", del.fn)
	if err != nil || len(purged) != 2 {
		t.Fatalf("PurgePackage = %+v, %v; want both platforms", purged, err)
	}
	if got := del.got(); len(got) != 2 {
		t.Fatalf("deleted keys = %v, want both objects", got)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, "nothing", "u", del.fn); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("PurgePackage of an unknown gem: err = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetByFilename(ctx, f.tenant, f.a, "other-1.0.0.gem"); err != nil {
		t.Fatalf("another gem was touched: %v", err)
	}
}

// The ever-hosted release check: a name is purged when every version of it,
// in every registry of the tenant, is purged.
func TestAllVersionsPurged(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()

	check := func(tenant, name string, want bool) {
		t.Helper()
		got, err := f.store.AllVersionsPurged(ctx, tenant, name)
		if err != nil || got != want {
			t.Fatalf("AllVersionsPurged(%s) = %v, %v; want %v", name, got, err, want)
		}
	}
	check(f.tenant, "left-pad", true) // nothing hosted
	f.publishDigest(t, f.tenant, f.a, "Left_Pad", "1.0.0", "ruby", "a")
	f.publishDigest(t, f.tenant, f.b, "left_pad", "1.0.0", "ruby", "a")
	other.publishDigest(t, other.tenant, other.a, "left_pad", "1.0.0", "ruby", "a")
	check(f.tenant, "left_pad", false)

	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, reg, "left_pad", "1.0.0", "", "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	check(f.tenant, "LEFT_PAD", false) // removed is not purged
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left_pad", "1.0.0", "", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(f.tenant, "left_pad", false) // registry b's is not
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, "left_pad", "1.0.0", "", "u", nil); err != nil {
		t.Fatal(err)
	}
	check(f.tenant, "left_pad", true)
	check(other.tenant, "left_pad", false) // another tenant's record is its own
}

// crash starts a push that never finishes: its claim stays pending until the
// returned cleanup runs.
func (f fixture) crash(t *testing.T, registryID, name, version, digest string) {
	t.Helper()
	v := testVersion(version, "ruby")
	v.ContentDigest = digest
	block := make(chan struct{})
	inStore := make(chan struct{})
	go func() {
		_, _, _ = f.store.PublishVersion(context.Background(), f.tenant, registryID, name, v, func(context.Context) error {
			close(inStore)
			<-block
			return errors.New("crashed")
		})
	}()
	<-inStore
	t.Cleanup(func() { close(block) })
}

// The reaper's store calls: a stale pending claim is listed and reaped with
// its gem row and its own content; a fresh claim, and ready, removed and
// purged rows are never listed or reaped; content another version references
// is kept.
func TestReaper_StaleClaimsOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "ready-one", "1.0.0", "ruby", "shared")
	f.publishDigest(t, f.tenant, f.a, "gone-one", "1.0.0", "ruby", "g")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "gone-one", "1.0.0", "", "u", ""); err != nil {
		t.Fatal(err)
	}
	f.publishDigest(t, f.tenant, f.a, "purged-one", "1.0.0", "ruby", "p")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "purged-one", "1.0.0", "", "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "purged-one", "1.0.0", "", "u", nil); err != nil {
		t.Fatal(err)
	}

	f.crash(t, f.a, "fresh-new", "1.0.0", "fresh")
	f.crash(t, f.a, "stale-new", "1.0.0", "stale")
	f.crash(t, f.a, "stale-shared", "1.0.0", "shared")
	if _, err := f.db.NewRaw("UPDATE rubygems_package_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ? AND state = 'pending' AND content_digest IN ('stale', 'shared')", f.a).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(-15 * time.Minute)
	claims, err := f.store.ListStalePending(ctx, cutoff, 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []rubygemspackage.PendingClaim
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
			t.Fatalf("ReapPending(%s) = %v, %v", c.Name, reaped, err)
		}
		// A second reap of the same claim does nothing.
		if reaped, err := f.store.ReapPending(ctx, c, cutoff, del.fn); err != nil || reaped {
			t.Fatalf("repeated ReapPending(%s) = %v, %v", c.Name, reaped, err)
		}
	}
	if got := del.got(); len(got) != 1 || got[0] != rubygemspackage.BlobKey(f.a, "stale") {
		t.Fatalf("deleted keys = %v, want only the claim's own object (the shared one stays)", got)
	}
	var rows int
	if err := f.db.NewRaw("SELECT count(*) FROM rubygems_packages WHERE registry_id = ? AND name_key = 'stale-new'", f.a).Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("the reaped claim's gem row stayed: rows = %d, err = %v", rows, err)
	}
	if err := f.db.NewRaw("SELECT count(*) FROM rubygems_packages WHERE registry_id = ? AND name_key = 'fresh-new'", f.a).Scan(ctx, &rows); err != nil || rows != 1 {
		t.Fatalf("a fresh claim's gem was reaped: rows = %d, err = %v", rows, err)
	}

	// Ready, removed and purged rows are not reapable, even when handed to
	// ReapPending with a stale-looking claim.
	for _, c := range []struct{ name, state string }{{"ready-one", "ready"}, {"gone-one", "removed"}, {"purged-one", "purged"}} {
		var id string
		if err := f.db.NewRaw("SELECT v.id FROM rubygems_package_versions v JOIN rubygems_packages p ON p.id = v.package_id WHERE v.registry_id = ? AND p.name = ?", f.a, c.name).Scan(ctx, &id); err != nil {
			t.Fatal(err)
		}
		claim := rubygemspackage.PendingClaim{ID: id, TenantID: f.tenant, RegistryID: f.a, Name: c.name, Version: "1.0.0", Since: time.Now().Add(-24 * time.Hour)}
		if reaped, err := f.store.ReapPending(ctx, claim, time.Now(), del.fn); err != nil || reaped {
			t.Fatalf("ReapPending of a %s row = %v, %v; want false", c.state, reaped, err)
		}
		if got := f.stateOf(t, f.a, c.name, "1.0.0", "ruby"); got != c.state {
			t.Fatalf("%s row state = %q, want %q", c.name, got, c.state)
		}
	}
	// The same claim handed in under another tenant's id finds nothing.
	other := newFixture(t)
	if reaped, err := f.store.ReapPending(ctx, rubygemspackage.PendingClaim{ID: mine[0].ID, TenantID: other.tenant, RegistryID: f.a}, cutoff, del.fn); err != nil || reaped {
		t.Fatalf("cross-tenant ReapPending = %v, %v", reaped, err)
	}
}

// A push whose claim the reaper took (together with its gem row) is told the
// claim was lost, not that the gem is missing, and nothing is published.
func TestReaper_PushAfterReapIsClaimLost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "slow-gem", testVersion("1.0.0", "ruby"), func(ctx context.Context) error {
		if _, err := f.db.NewRaw("UPDATE rubygems_package_versions SET pending_since = now() - interval '1 hour' WHERE registry_id = ?", f.a).Exec(ctx); err != nil {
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
	if !errors.Is(err, rubygemspackage.ErrClaimLost) {
		t.Fatalf("err = %v, want ErrClaimLost", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "slow-gem"); !errors.Is(err, rubygemspackage.ErrNotFound) {
		t.Fatalf("a reaped push left a gem: err = %v", err)
	}
	// The version can be pushed again.
	f.publishDigest(t, f.tenant, f.a, "slow-gem", "1.0.0", "ruby", "d")
}

// A push's claim cannot be made while a purge is deciding which content to
// delete: it waits for the delete, then writes its content after it, so the
// purge never deletes content a new claim relies on.
func TestPurge_ClaimWaitsForTheContentDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "same")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "u", ""); err != nil {
		t.Fatal(err)
	}

	deleting := make(chan struct{})
	finishDelete := make(chan struct{})
	purged := make(chan error, 1)
	go func() {
		_, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "1.0.0", "", "u", func(context.Context, []string) error {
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
		v := testVersion("2.0.0", "ruby")
		v.ContentDigest = "same"
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "left-pad", v, func(context.Context) error {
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
		t.Fatal("the push never wrote its content")
	}
}

// Removal racing pushes of the same gem: whatever the interleaving, no
// version is both served and tombstoned, a removed version is never pushed
// again, and every push gets a clean answer.
func TestRemoval_ConcurrentWithPush(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	for round := range 6 {
		name := "race-" + strings.Repeat("x", round+1)
		f.publishDigest(t, f.tenant, f.a, name, "1.0.0", "ruby", "d1")

		var wg sync.WaitGroup
		start := make(chan struct{})
		outcomes := make(chan error, 12)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, name, "1.0.0", "", "u", "")
			outcomes <- err
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, name, "u", "")
			outcomes <- err
		}()
		for i, v := range []string{"1.0.0", "1.0", "2.0.0", "2.0.0", "3.0.0"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				pv := testVersion(v, "ruby")
				pv.ContentDigest = "d" + strings.Repeat("z", i)
				_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, name, pv, ok)
				outcomes <- err
			}()
		}
		close(start)
		wg.Wait()
		close(outcomes)
		for err := range outcomes {
			switch {
			case err == nil,
				errors.Is(err, rubygemspackage.ErrNotFound),
				errors.Is(err, rubygemspackage.ErrRemoved),
				errors.Is(err, rubygemspackage.ErrVersionExists),
				errors.Is(err, rubygemspackage.ErrVersionRemoved),
				errors.Is(err, rubygemspackage.ErrVersionPending):
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}

		var bad int
		err := f.db.NewRaw(`SELECT count(*) FROM rubygems_package_versions v
			JOIN rubygems_packages p ON p.id = v.package_id
			WHERE v.registry_id = ? AND p.name = ? AND v.state = 'ready'
			AND EXISTS (SELECT 1 FROM registry_tombstones t WHERE t.registry_id = v.registry_id AND t.ecosystem = 'rubygems'
				AND t.name_key = ? AND t.version_key = v.version_key)`, f.a, name, rubygemspackage.NameKey(name)).Scan(ctx, &bad)
		if err != nil || bad != 0 {
			t.Fatalf("round %d: %d versions are both ready and tombstoned (err %v)", round, bad, err)
		}
		var pending int
		if err := f.db.NewRaw("SELECT count(*) FROM rubygems_package_versions WHERE registry_id = ? AND state = 'pending'", f.a).Scan(ctx, &pending); err != nil || pending != 0 {
			t.Fatalf("round %d: %d claims were left pending (err %v)", round, pending, err)
		}
	}
}

// Purging a registry deletes its gem and version rows (the hook) and leaves
// the tombstones, so a name and version removed or purged there stay refused.
func TestRemoval_RegistryPurgeKeepsTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	f.publishDigest(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby", "a")
	f.publishDigest(t, f.tenant, f.a, "left-pad", "2.0.0", "ruby", "b")
	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "left-pad", v, "", "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "left-pad", "2.0.0", "", "u", nil); err != nil {
		t.Fatal(err)
	}

	hook := rubygemspackage.NewPurgeHook(f.store)
	if err := hook.PurgeRegistry(ctx, registries.Registry{ID: f.a, TenantID: f.tenant, Ecosystem: ecosystem.RubyGems}); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	var left int
	if err := f.db.NewRaw("SELECT count(*) FROM rubygems_package_versions WHERE registry_id = ?", f.a).Scan(ctx, &left); err != nil || left != 0 {
		t.Fatalf("version rows left = %d, err = %v", left, err)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, "left-pad", "1.0.0", "ruby"); k != tombstones.KindRemoved {
		t.Fatalf("removed tombstone after the registry purge = %q", k)
	}
	if k := f.tombstoneKind(t, f.tenant, f.a, "left-pad", "2.0.0", "ruby"); k != tombstones.KindPurged {
		t.Fatalf("purged tombstone after the registry purge = %q", k)
	}
}
