package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// publishDigest publishes version of id with the given content digest.
func (f fixture) publishDigest(t *testing.T, registryID, id, version, digest string) nugetpackage.Version {
	t.Helper()
	v := testVersion(t, version)
	v.ContentDigest = digest
	_, out, err := f.store.PublishVersion(context.Background(), f.tenant, registryID, id, v, ok)
	if err != nil {
		t.Fatalf("publish %s %s: %v", id, version, err)
	}
	return out
}

func (f fixture) tombstoned(t *testing.T, registryID, id, version string) bool {
	t.Helper()
	got, err := f.tombs.IsTombstoned(context.Background(), f.tenant, registryID, registries.NuGet, id, version)
	if err != nil {
		t.Fatalf("IsTombstoned(%s): %v", version, err)
	}
	return got
}

func (f fixture) tombstoneKinds(t *testing.T, registryID string) map[string]tombstones.Kind {
	t.Helper()
	page, err := f.tombs.List(context.Background(), f.tenant, registryID, tombstones.Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]tombstones.Kind{}
	for _, r := range page.Records {
		out[r.VersionKey] = r.Kind
	}
	return out
}

// versionState is the state of the version row of a registry, "" if none.
func (f fixture) versionState(t *testing.T, registryID, version string) string {
	t.Helper()
	var states []string
	err := f.db.NewRaw("SELECT state FROM nuget_package_versions WHERE registry_id = ? AND version = ?", registryID, version).
		Scan(context.Background(), &states)
	if err != nil || len(states) == 0 {
		return ""
	}
	return states[0]
}

func deleteInto(deleted *[]string) func(context.Context, []string) error {
	return func(_ context.Context, keys []string) error {
		*deleted = append(*deleted, keys...)
		return nil
	}
}

func sha(c string) string { return strings.Repeat(c, 64) }

// A removal turns the row removed and writes the removed tombstone on the
// canonical version in one step, listed or not: every spelling of the version
// is then refused at the claim, other versions are unaffected, and a registry
// or tenant it does not belong to cannot reach it.
func TestStore_RemoveVersion_TombstonesTheCanonicalVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "2.0.0-Beta", sha("b"))
	f.publishDigest(t, f.a, "Acme.Widgets", "3.0.0", sha("c"))
	f.publishDigest(t, f.b, "Acme.Widgets", "1.0.0", sha("d"))
	if _, _, err := f.store.SetListed(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", false); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.GetPackage(ctx, f.tenant, f.a, "Acme.Widgets")
	if err != nil {
		t.Fatal(err)
	}

	// Another registry, another tenant and unknown input find nothing.
	for _, c := range []struct{ tenant, registry, id, version string }{
		{f.tenant, f.b, "acme.widgets", "2.0.0-beta"},
		{"00000000-0000-0000-0000-0000000000f1", f.a, "acme.widgets", "1.0.0"},
		{f.tenant, f.a, "acme.nothing", "1.0.0"},
		{f.tenant, f.a, "acme.widgets", "9.9.9"},
		{f.tenant, f.a, "acme.widgets", "not a version"},
	} {
		if _, _, err := f.store.RemoveVersion(ctx, c.tenant, c.registry, c.id, c.version, "admin", ""); !errors.Is(err, nugetpackage.ErrNotFound) {
			t.Fatalf("RemoveVersion(%+v): err = %v, want ErrNotFound", c, err)
		}
	}

	// Spelled differently from the push: 1.0 is 1.0.0, the label is case
	// insensitive and build metadata is ignored.
	pkg, removed, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "ACME.WIDGETS", "1.0", "admin", "bad build")
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if removed.State != nugetpackage.StateRemoved || removed.RemovedAt == nil || removed.RemovedBy != "admin" || removed.Version != "1.0.0" {
		t.Fatalf("removed = %+v", removed)
	}
	if pkg.Revision <= before.Revision {
		t.Fatalf("revision %d did not move past %d", pkg.Revision, before.Revision)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "2.0.0-BETA+meta", "admin", ""); err != nil {
		t.Fatalf("remove of a prerelease spelling: %v", err)
	}

	for _, spelling := range []string{"1.0.0", "1.0", "1.0.0.0", "1.0.0+build"} {
		if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme.widgets", testVersion(t, spelling), func(context.Context) error {
			t.Errorf("store ran for removed version %s", spelling)
			return nil
		}); !errors.Is(err, nugetpackage.ErrVersionRemoved) {
			t.Fatalf("publish %s over a removal: err = %v, want ErrVersionRemoved", spelling, err)
		}
	}
	if !f.tombstoned(t, f.a, "acme.widgets", "1.0.0.0") || !f.tombstoned(t, f.a, "ACME.Widgets", "2.0.0-beta") {
		t.Fatal("removed versions are not tombstoned")
	}
	if f.tombstoned(t, f.a, "acme.widgets", "3.0.0") || f.tombstoned(t, f.b, "acme.widgets", "1.0.0") {
		t.Fatal("another version or registry was tombstoned")
	}
	if kinds := f.tombstoneKinds(t, f.a); len(kinds) != 2 {
		t.Fatalf("tombstones = %v, want the two removed versions", kinds)
	}

	// Gone from every read, listed or not; other versions and registries stay.
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a removed version: err = %v", err)
	}
	_, versions, err := f.store.ListVersions(ctx, f.tenant, f.a, "acme.widgets")
	if err != nil || len(versions) != 1 || versions[0].Version != "3.0.0" {
		t.Fatalf("ListVersions = %+v, %v; want only 3.0.0", versions, err)
	}
	if _, _, err := f.store.SetListed(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", true); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("SetListed on a removed version: err = %v", err)
	}
	if _, _, err := f.store.SetDeprecation(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", &nugetpackage.Deprecation{Reasons: []string{"Other"}}); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("SetDeprecation on a removed version: err = %v", err)
	}
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.b, "acme.widgets", "1.0.0"); err != nil {
		t.Fatalf("the other registry's version: %v", err)
	}
	// Removing again, and restoring a version that is not removed, are refused.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", ""); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("second removal: err = %v, want ErrNotFound", err)
	}
}

// Removing a package removes every ready version and keeps the package row.
func TestStore_RemovePackage_KeepsTheRow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.1.0", sha("b"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.2.0", sha("c"))
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.b, "acme.widgets", "admin", ""); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("RemovePackage in a registry without it: err = %v", err)
	}
	_, removed, err := f.store.RemovePackage(ctx, f.tenant, f.a, "Acme.Widgets", "admin", "retired")
	if err != nil || len(removed) != 2 {
		t.Fatalf("RemovePackage = %+v, %v; want the two published versions", removed, err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", ""); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, "acme.widgets"); err != nil {
		t.Fatalf("the package row must stay with the registry: %v", err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, "acme.widgets"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("ListVersions of a package with none published: err = %v", err)
	}
	if got := f.tombstoneKinds(t, f.a); len(got) != 3 {
		t.Fatalf("tombstones = %v, want all three versions", got)
	}
}

// Restore works inside the window and clears the removed tombstone; outside
// it, after a purge, and for a version that is not removed it is refused.
func TestStore_RestoreVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "2.0.0", sha("b"))
	f.publishDigest(t, f.a, "Acme.Widgets", "3.0.0", sha("c"))
	window := time.Now().Add(-time.Hour)

	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", window); !errors.Is(err, nugetpackage.ErrNotRemoved) {
		t.Fatalf("restore of a ready version: err = %v, want ErrNotRemoved", err)
	}
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.b, "acme.widgets", "1.0.0", window); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("restore through another registry: err = %v", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, "acme.widgets", "1.0.0", window); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("restore through another tenant: err = %v", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "acme.widgets", "9.9.9", window); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v", err)
	}

	before, _ := f.store.GetPackage(ctx, f.tenant, f.a, "acme.widgets")
	pkg, restored, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "ACME.WIDGETS", "1.0", window)
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if restored.State != nugetpackage.StateReady || restored.RemovedAt != nil || restored.RemovedBy != "" || pkg.Revision <= before.Revision {
		t.Fatalf("restored = %+v, revision %d -> %d", restored, before.Revision, pkg.Revision)
	}
	if f.tombstoned(t, f.a, "acme.widgets", "1.0.0") {
		t.Fatal("the tombstone survived the restore")
	}
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0"); err != nil {
		t.Fatalf("a restored version must be served: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme.widgets", testVersion(t, "1.0.0"), ok); !errors.Is(err, nugetpackage.ErrVersionExists) {
		t.Fatalf("publish over a restored version: err = %v, want ErrVersionExists", err)
	}

	// Removed before the window: refused, and still tombstoned.
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "acme.widgets", "2.0.0", time.Now().Add(time.Hour)); !errors.Is(err, nugetpackage.ErrRetentionEnded) {
		t.Fatalf("restore past retention: err = %v, want ErrRetentionEnded", err)
	}
	if !f.tombstoned(t, f.a, "acme.widgets", "2.0.0") {
		t.Fatal("a refused restore cleared the tombstone")
	}
	// A purged version cannot come back.
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "3.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, "acme.widgets", "3.0.0", window); !errors.Is(err, nugetpackage.ErrPurged) {
		t.Fatalf("restore of a purged version: err = %v, want ErrPurged", err)
	}
}

// Purge marks the removed version purged, upgrades its tombstone, deletes the
// content no other version references and is repeatable; it refuses a ready
// version.
func TestStore_PurgeVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.1.0", sha("shared"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.2.0", sha("shared"))
	f.publishDigest(t, f.b, "Acme.Widgets", "1.0.0", sha("a"))

	var deleted []string
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", deleteInto(&deleted)); !errors.Is(err, nugetpackage.ErrNotRemoved) {
		t.Fatalf("purge of a ready version: err = %v, want ErrNotRemoved", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a refused purge deleted %v", deleted)
	}
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, "acme.widgets", "1.1.0", "admin", deleteInto(&deleted)); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("purge through another registry: err = %v", err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "9.9.9", "admin", deleteInto(&deleted)); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("purge of an unknown version: err = %v", err)
	}

	_, purged, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "ACME.WIDGETS", "1.0", "admin", deleteInto(&deleted))
	if err != nil || purged.State != nugetpackage.StatePurged {
		t.Fatalf("PurgeVersion = %+v, %v", purged, err)
	}
	// The other registry's copy has the same digest but another key.
	if len(deleted) != 1 || deleted[0] != nugetpackage.BlobKey(f.a, sha("a")) {
		t.Fatalf("deleted = %v, want only this registry's object", deleted)
	}
	if got := f.tombstoneKinds(t, f.a)["1.0.0"]; got != tombstones.KindPurged {
		t.Fatalf("tombstone kind = %q, want purged", got)
	}

	// A shared object stays while another row references it, even a removed one.
	deleted = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.1.0", "admin", deleteInto(&deleted)); err != nil || len(deleted) != 0 {
		t.Fatalf("purge of a shared object: %v, deleted %v; want it kept", err, deleted)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.2.0", "admin", deleteInto(&deleted)); err != nil || len(deleted) != 1 {
		t.Fatalf("purge of the last reference: %v, deleted %v", err, deleted)
	}

	// Repeatable: a purge whose delete failed is retried and deletes again.
	deleted = nil
	failing := func(context.Context, []string) error { return errors.New("storage down") }
	f.publishDigest(t, f.a, "Acme.Widgets", "2.0.0", sha("retry"))
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "2.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, v, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "2.0.0", "admin", failing); err == nil || v.State != nugetpackage.StatePurged {
		t.Fatalf("purge with a failing delete = %+v, %v; want an error with the row purged", v, err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "2.0.0", "admin", deleteInto(&deleted)); err != nil || len(deleted) != 1 {
		t.Fatalf("retry = %v, deleted %v", err, deleted)
	}
	if !f.tombstoned(t, f.a, "acme.widgets", "2.0.0") {
		t.Fatal("purged versions stay tombstoned")
	}
}

// PurgePackage refuses while a version is still published and otherwise
// purges every removed version.
func TestStore_PurgePackage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.1.0", sha("b"))
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	var deleted []string
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", deleteInto(&deleted)); !errors.Is(err, nugetpackage.ErrNotRemoved) {
		t.Fatalf("PurgePackage with a ready version: err = %v, want ErrNotRemoved", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a refused purge deleted %v", deleted)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.b, "acme.widgets", "admin", nil); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("PurgePackage in another registry: err = %v", err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", ""); err != nil {
		t.Fatal(err)
	}
	_, purged, err := f.store.PurgePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", deleteInto(&deleted))
	if err != nil || len(purged) != 2 || len(deleted) != 2 {
		t.Fatalf("PurgePackage = %+v, %v, deleted %v", purged, err, deleted)
	}
	for _, v := range purged {
		if v.State != nugetpackage.StatePurged {
			t.Fatalf("state = %s", v.State)
		}
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", nil); err != nil {
		t.Fatalf("repeated PurgePackage: %v", err)
	}
}

// AllVersionsPurged is tenant-wide over the id's registries, keyed on the
// lowercase id, and true for an id with no rows.
func TestStore_AllVersionsPurged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	check := func(id string, want bool) {
		t.Helper()
		got, err := f.store.AllVersionsPurged(ctx, f.tenant, id)
		if err != nil || got != want {
			t.Fatalf("AllVersionsPurged(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
	check("Acme.Never", true)
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.b, "Acme.Widgets", "1.0.0", sha("b"))
	check("ACME.widgets", false)
	for _, r := range []string{f.a, f.b} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, r, "acme.widgets", "1.0.0", "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	check("acme.widgets", false)
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	check("acme.widgets", false) // the other registry's copy is only removed
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, "acme.widgets", "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	check("acme.widgets", true)
	got, err := f.store.AllVersionsPurged(ctx, "00000000-0000-0000-0000-0000000000f1", "acme.widgets")
	if err != nil || !got {
		t.Fatalf("another tenant's view = %v, %v; want true", got, err)
	}
}

// A push's claim waits while a purge decides which objects are unreferenced
// and deletes them, so the claim cannot adopt content that is about to go: the
// claim, and the write of its content, come after the delete.
func TestStore_ClaimWaitsForAContentDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("same"))
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	inDelete, release := make(chan struct{}), make(chan struct{})
	var deleted atomic.Bool
	purgeDone := make(chan error, 1)
	go func() {
		_, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", func(context.Context, []string) error {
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
		v.ContentDigest = sha("same")
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", v, func(context.Context) error {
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
		t.Fatal("the push wrote its content before the delete finished")
	}
}

// ListStalePending lists only pending claims older than the cutoff and never a
// ready, removed or purged row; ReapPending deletes the claim and the package
// row it alone kept, and never touches anything else.
func TestStore_Reaper(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("1"))
	f.publishDigest(t, f.a, "Acme.Widgets", "2.0.0", sha("2"))
	f.publishDigest(t, f.a, "Acme.Widgets", "3.0.0", sha("3"))
	for _, v := range []string{"2.0.0", "3.0.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "3.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}

	// A claim of a package with nothing else, and one next to other versions.
	var wg sync.WaitGroup
	for _, c := range []struct{ id, version, digest string }{
		{"Acme.Lonely", "1.0.0", sha("l")},
		{"Acme.Widgets", "4.0.0", sha("d")},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			v := testVersion(t, c.version)
			v.ContentDigest = c.digest
			_, _, _ = f.store.PublishVersion(ctx, f.tenant, f.a, c.id, v, func(context.Context) error { panic("crashed") })
		}()
	}
	wg.Wait()

	mine := func(cutoff time.Time) []nugetpackage.PendingClaim {
		all, err := f.store.ListStalePending(ctx, cutoff, 100000)
		if err != nil {
			t.Fatal(err)
		}
		var out []nugetpackage.PendingClaim
		for _, c := range all {
			if c.TenantID == f.tenant {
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
		reaped, err := f.store.ReapPending(ctx, c, cutoff, deleteInto(&deleted))
		if err != nil || !reaped {
			t.Fatalf("ReapPending(%+v) = %v, %v", c, reaped, err)
		}
		if reaped, err := f.store.ReapPending(ctx, c, cutoff, deleteInto(&deleted)); err != nil || reaped {
			t.Fatalf("second ReapPending = %v, %v", reaped, err)
		}
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted = %v, want the two claims' own objects", deleted)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, "acme.lonely"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("the package only the claim kept: err = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, "acme.widgets"); err != nil {
		t.Fatalf("the package with other versions: %v", err)
	}
	for v, want := range map[string]string{
		"1.0.0": nugetpackage.StateReady, "2.0.0": nugetpackage.StateRemoved, "3.0.0": nugetpackage.StatePurged,
	} {
		if got := f.versionState(t, f.a, v); got != want {
			t.Fatalf("state of %s = %s, want %s", v, got, want)
		}
	}
	if got := mine(cutoff); len(got) != 0 {
		t.Fatalf("claims left after the reap: %+v", got)
	}
	// A reaped version pushes again.
	f.publishDigest(t, f.a, "Acme.Widgets", "4.0.0", sha("r"))
}

// A claim that finishes before the reaper looks at it is not reaped.
func TestStore_ReapPending_RespectsAFinishedPush(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	started, finish := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, "1.0.0"), func(context.Context) error {
			close(started)
			<-finish
			return nil
		})
		done <- err
	}()
	<-started
	var claim nugetpackage.PendingClaim
	all, err := f.store.ListStalePending(ctx, time.Now().Add(time.Hour), 100000)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.TenantID == f.tenant {
			claim = c
		}
	}
	if claim.ID == "" {
		t.Fatal("the in-flight claim was not listed")
	}
	if reaped, err := f.store.ReapPending(ctx, claim, time.Now().Add(-time.Hour), nil); err != nil || reaped {
		t.Fatalf("ReapPending with a cutoff before the claim = %v, %v; want skipped", reaped, err)
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatalf("publish: %v", err)
	}
	if reaped, err := f.store.ReapPending(ctx, claim, time.Now().Add(time.Hour), nil); err != nil || reaped {
		t.Fatalf("ReapPending of a finished push = %v, %v; want skipped", reaped, err)
	}
	if got := f.versionState(t, f.a, "1.0.0"); got != nugetpackage.StateReady {
		t.Fatalf("state = %s, want ready", got)
	}
}

// A claim a reaper took while its push was still writing loses the push with
// ErrClaimLost instead of publishing.
func TestStore_ReapPending_TakesAStaleClaimFromAStalledPush(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	started, finish := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, "1.0.0"), func(context.Context) error {
			close(started)
			<-finish
			return nil
		})
		done <- err
	}()
	<-started
	cutoff := time.Now().Add(time.Hour)
	all, err := f.store.ListStalePending(ctx, cutoff, 100000)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.TenantID != f.tenant {
			continue
		}
		if reaped, err := f.store.ReapPending(ctx, c, cutoff, nil); err != nil || !reaped {
			t.Fatalf("ReapPending = %v, %v", reaped, err)
		}
	}
	close(finish)
	if err := <-done; !errors.Is(err, nugetpackage.ErrClaimLost) {
		t.Fatalf("publish after the claim was reaped: err = %v, want ErrClaimLost", err)
	}
	if _, _, err := f.store.GetVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("a reaped claim published: err = %v", err)
	}
}

// Removals racing publishes of the same package never leave a version both
// served and tombstoned, and a removed version is never published again.
func TestStore_ConcurrentRemovalAndPublish(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("seed"))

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
	run(func() { _, _, _ = f.store.RemovePackage(ctx, f.tenant, f.a, "acme.widgets", "admin", "") })
	run(func() { _, _, _ = f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", "1.0.0", "admin", "") })
	for _, v := range versions[1:] {
		run(func() {
			_, _, _ = f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, v), ok)
		})
	}
	close(start)
	wg.Wait()

	for _, v := range versions {
		_, _, getErr := f.store.GetVersion(ctx, f.tenant, f.a, "acme.widgets", v)
		served := getErr == nil
		tombed := f.tombstoned(t, f.a, "acme.widgets", v)
		if tombed && served {
			t.Fatalf("version %s is both served and tombstoned", v)
		}
		if f.versionState(t, f.a, v) == nugetpackage.StateRemoved && !tombed {
			t.Fatalf("version %s is removed without a tombstone", v)
		}
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "Acme.Widgets", testVersion(t, "1.0.0"), ok); !errors.Is(err, nugetpackage.ErrVersionRemoved) {
		t.Fatalf("publish over the removed seed: err = %v, want ErrVersionRemoved", err)
	}
}

// A registry purge deletes the package and version rows through its hook and
// leaves the tombstones.
func TestStore_RegistryPurgeKeepsTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publishDigest(t, f.a, "Acme.Widgets", "1.0.0", sha("a"))
	f.publishDigest(t, f.a, "Acme.Widgets", "1.1.0", sha("b"))
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, "acme.widgets", v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, "acme.widgets", "1.1.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	reg, err := f.regs.Get(ctx, f.tenant, f.a)
	if err != nil {
		t.Fatal(err)
	}
	if err := nugetpackage.NewPurgeHook(f.store).PurgeRegistry(ctx, reg); err != nil {
		t.Fatalf("PurgeRegistry: %v", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, "acme.widgets"); !errors.Is(err, nugetpackage.ErrNotFound) {
		t.Fatalf("package after the registry purge: err = %v", err)
	}
	if got := f.tombstoneKinds(t, f.a); got["1.0.0"] != tombstones.KindRemoved || got["1.1.0"] != tombstones.KindPurged {
		t.Fatalf("tombstones = %v, want both kept", got)
	}
	if err := nugetpackage.NewPurgeHook(f.store).PurgeRegistry(ctx, reg); err != nil {
		t.Fatalf("second PurgeRegistry: %v", err)
	}
}
