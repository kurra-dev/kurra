package postgres_test

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

const moduleName = "acme/vpc/aws"

func versionWithDigest(version, digest string) terraformpackage.Version {
	v := testVersion(version)
	v.ContentDigest = digest
	return v
}

func (f fixture) publish(t *testing.T, registryID, version, digest string) {
	t.Helper()
	if _, _, err := f.store.PublishVersion(context.Background(), f.tenant, registryID, ns, name, sys, versionWithDigest(version, digest), ok); err != nil {
		t.Fatalf("publish %s: %v", version, err)
	}
}

func (f fixture) tombstone(t *testing.T, registryID, tombName, version string) (tombstones.Kind, bool) {
	t.Helper()
	page, err := f.tombs.List(context.Background(), f.tenant, registryID, tombstones.Filter{Name: tombName})
	if err != nil {
		t.Fatal(err)
	}
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Records {
		if r.VersionKey == key {
			return r.Kind, true
		}
	}
	return "", false
}

// collect returns a delete callback that records the keys it was asked to
// delete.
func collect(into *[]string) func(context.Context, []string) error {
	return func(_ context.Context, keys []string) error {
		*into = append(*into, keys...)
		return nil
	}
}

func sorted(keys []string) []string {
	out := append([]string(nil), keys...)
	sort.Strings(out)
	return out
}

// A removal hides the version on every read, tombstones its canonical key in
// the same transaction, and the release is refused under every spelling, on
// both publish and remove. Other versions, registries and tenants are
// untouched.
func TestRemoval_Module_RemoveHidesAndTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0+x", "d1")
	f.publish(t, f.a, "1.1.0", "d2")
	f.publish(t, f.b, "1.0.0", "d1")

	// Another tenant's id for this registry finds nothing, and so does a
	// spelling that is not a version.
	if _, _, err := f.store.RemoveVersion(ctx, uuid.NewString(), f.a, ns, name, sys, "1.0.0", "x", ""); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("remove through another tenant: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "not-a-version", "x", ""); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("remove an invalid version: err = %v, want ErrNotFound", err)
	}

	_, removed, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "v1.0.0+other", "admin-1", "bad release")
	if err != nil {
		t.Fatal(err)
	}
	if removed.State != terraformpackage.StateRemoved || removed.RemovedAt == nil || removed.RemovedBy != "admin-1" || removed.Version != "1.0.0+x" {
		t.Fatalf("removed version = %+v", removed)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a removed version: err = %v, want ErrNotFound", err)
	}
	_, vs, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys)
	if err != nil || len(vs) != 1 || vs[0].VersionKey != "1.1.0" {
		t.Fatalf("ListVersions = %+v, %v; want only 1.1.0", vs, err)
	}
	if kind, found := f.tombstone(t, f.a, moduleName, "1.0.0"); !found || kind != tombstones.KindRemoved {
		t.Fatalf("tombstone = %q, %v; want a removed tombstone", kind, found)
	}
	// The registry's other version, the same version in another registry and the
	// module's name in no tombstone stay as they were.
	if _, found := f.tombstone(t, f.a, moduleName, "1.1.0"); found {
		t.Fatal("a tombstone appeared on the other version")
	}
	if _, found := f.tombstone(t, f.b, moduleName, "1.0.0"); found {
		t.Fatal("a tombstone appeared in the other registry")
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.b, ns, name, sys, "1.0.0"); err != nil {
		t.Fatalf("the other registry lost its copy: %v", err)
	}

	for _, spelling := range []string{"1.0.0", "v1.0.0", "1.0.0+rebuild", "v1.0.0+a.1"} {
		calls := 0
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest(spelling, "new"), func(context.Context) error { calls++; return nil })
		if !errors.Is(err, terraformpackage.ErrVersionRemoved) || calls != 0 {
			t.Errorf("publish %s over a removed version: err = %v, store calls = %d; want ErrVersionRemoved and no write", spelling, err, calls)
		}
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "x", ""); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("second removal: err = %v, want ErrNotFound", err)
	}
}

// Removing a module removes every ready version, keeps the module row so its
// address stays the registry's, and leaves removed ones removed.
func TestRemoval_Module_RemovePackage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "d1")
	f.publish(t, f.a, "1.1.0", "d2")
	f.publish(t, f.a, "1.2.0", "d3")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "x", ""); err != nil {
		t.Fatal(err)
	}
	_, removed, err := f.store.RemovePackage(ctx, f.tenant, f.a, ns, name, sys, "admin", "retire")
	if err != nil || len(removed) != 2 {
		t.Fatalf("RemovePackage = %+v, %v; want the two published versions", removed, err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("ListVersions with nothing published: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemovePackage(ctx, f.tenant, f.a, ns, name, sys, "admin", ""); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("RemovePackage with nothing published: err = %v, want ErrNotFound", err)
	}
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if kind, found := f.tombstone(t, f.a, moduleName, v); !found || kind != tombstones.KindRemoved {
			t.Errorf("tombstone %s = %q, %v", v, kind, found)
		}
	}
	// A new version still publishes into the same module.
	f.publish(t, f.a, "2.0.0", "d4")
}

// Restore works inside the retention window and clears the removed tombstone;
// after the window, after a purge or for a version that is not removed it
// refuses.
func TestRemoval_Module_Restore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "d1")
	longAgo := time.Now().Add(-time.Hour)

	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", longAgo); !errors.Is(err, terraformpackage.ErrNotRemoved) {
		t.Fatalf("restore of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "9.9.9", longAgo); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: err = %v, want ErrNotFound", err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", time.Now().Add(time.Hour)); !errors.Is(err, terraformpackage.ErrRetentionEnded) {
		t.Fatalf("restore past the retention: err = %v, want ErrRetentionEnded", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, uuid.NewString(), f.a, ns, name, sys, "1.0.0", longAgo); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("restore through another tenant: err = %v, want ErrNotFound", err)
	}

	_, v, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "v1.0.0+meta", longAgo)
	if err != nil || v.State != terraformpackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" {
		t.Fatalf("RestoreVersion = %+v, %v", v, err)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); err != nil {
		t.Fatalf("GetVersion after a restore: %v", err)
	}
	if _, found := f.tombstone(t, f.a, moduleName, "1.0.0"); found {
		t.Fatal("the removed tombstone survived a restore")
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest("1.0.0", "d1"), ok); !errors.Is(err, terraformpackage.ErrVersionExists) {
		t.Fatalf("publish over the restored version: err = %v, want ErrVersionExists", err)
	}

	// After a purge the content is gone and so is the way back.
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", longAgo); !errors.Is(err, terraformpackage.ErrPurged) {
		t.Fatalf("restore of a purged version: err = %v, want ErrPurged", err)
	}
}

// A purge keeps a permanent purged tombstone, deletes only the objects no live
// row of the registry references, is repeatable, and refuses published
// content.
func TestRemoval_Module_PurgeKeepsTombstoneAndSharedContent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "shared")
	f.publish(t, f.a, "1.1.0", "shared")
	f.publish(t, f.a, "1.2.0", "own")
	f.publish(t, f.b, "1.0.0", "shared")

	var deleted []string
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", collect(&deleted)); !errors.Is(err, terraformpackage.ErrNotRemoved) {
		t.Fatalf("purge of a published version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := f.store.PurgePackage(ctx, f.tenant, f.a, ns, name, sys, "admin", collect(&deleted)); !errors.Is(err, terraformpackage.ErrNotFound) && !errors.Is(err, terraformpackage.ErrNotRemoved) {
		t.Fatalf("purge of a package with published versions: err = %v, want ErrNotRemoved", err)
	}
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}

	// 1.1.0 still holds the shared content.
	if _, v, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "v1.0.0", "admin", collect(&deleted)); err != nil || v.State != terraformpackage.StatePurged {
		t.Fatalf("PurgeVersion = %+v, %v", v, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a purge deleted %v while another version references the content", deleted)
	}
	if kind, found := f.tombstone(t, f.a, moduleName, "1.0.0"); !found || kind != tombstones.KindPurged {
		t.Fatalf("tombstone after purge = %q, %v; want purged", kind, found)
	}
	// Purging the last holder deletes the object; the same version in another
	// registry keeps its own object, which lives under another prefix.
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.1.0", "admin", collect(&deleted)); err != nil {
		t.Fatal(err)
	}
	if want := []string{terraformpackage.BlobKey(f.a, "shared")}; len(deleted) != 1 || deleted[0] != want[0] {
		t.Fatalf("deleted = %v, want %v", deleted, want)
	}
	// Repeatable: purging a purged version deletes again, so a failed delete is
	// retried.
	deleted = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.1.0", "admin", collect(&deleted)); err != nil || len(deleted) != 1 {
		t.Fatalf("repeated purge: deleted = %v, err = %v; want the delete again", deleted, err)
	}
	failing := errors.New("storage down")
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.2.0", "admin", func(context.Context, []string) error { return failing }); !errors.Is(err, failing) {
		t.Fatalf("purge with a failing delete: err = %v, want %v", err, failing)
	}
	deleted = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.2.0", "admin", collect(&deleted)); err != nil || len(deleted) != 1 || deleted[0] != terraformpackage.BlobKey(f.a, "own") {
		t.Fatalf("retried purge: deleted = %v, err = %v", deleted, err)
	}
	if kind, found := f.tombstone(t, f.a, moduleName, "1.2.0"); !found || kind != tombstones.KindPurged {
		t.Fatalf("tombstone after the failed purge = %q, %v; want purged", kind, found)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.b, ns, name, sys, "1.0.0"); err != nil {
		t.Fatalf("the other registry's copy: %v", err)
	}

	// A purge of the whole module with every version purged is allowed and
	// repeats the delete.
	deleted = nil
	_, all, err := f.store.PurgePackage(ctx, f.tenant, f.a, ns, name, sys, "admin", collect(&deleted))
	if err != nil || len(all) != 3 {
		t.Fatalf("PurgePackage = %+v, %v", all, err)
	}
	if got, want := sorted(deleted), sorted([]string{terraformpackage.BlobKey(f.a, "shared"), terraformpackage.BlobKey(f.a, "own")}); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("deleted = %v, want %v", got, want)
	}
	if _, _, err := f.store.PurgeVersion(ctx, uuid.NewString(), f.a, ns, name, sys, "1.0.0", "admin", nil); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("purge through another tenant: err = %v, want ErrNotFound", err)
	}
}

// The ever-hosted release question: a module counts as purged only when every
// version in every hosted registry of the tenant is.
func TestRemoval_Module_AllVersionsPurged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	purged := func() bool {
		t.Helper()
		p, err := f.store.AllVersionsPurged(ctx, f.tenant, ns, name, sys)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !purged() {
		t.Fatal("a module with no rows is not purged")
	}
	f.publish(t, f.a, "1.0.0", "d1")
	f.publish(t, f.b, "1.0.0", "d1")
	if purged() {
		t.Fatal("a published module reads as purged")
	}
	for _, reg := range []string{f.a, f.b} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, reg, ns, name, sys, "1.0.0", "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if purged() {
		t.Fatal("removed (not purged) content reads as purged")
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if purged() {
		t.Fatal("one registry purged, the other not")
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, ns, name, sys, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if !purged() {
		t.Fatal("every version purged but the check says no")
	}
	if p, err := f.store.AllVersionsPurged(ctx, uuid.NewString(), ns, name, sys); err != nil || !p {
		t.Fatalf("another tenant's check = %v, %v; want true (nothing there)", p, err)
	}
}

// A registry purge deletes the rows and keeps the tombstones.
func TestRemoval_Module_RegistryPurgeKeepsTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "d1")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.ListVersions(ctx, f.tenant, f.a, ns, name, sys); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("rows survived the registry purge: %v", err)
	}
	if _, found := f.tombstone(t, f.a, moduleName, "1.0.0"); !found {
		t.Fatal("the registry purge deleted the tombstone")
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest("1.0.0", "d1"), ok); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
		t.Fatalf("publish after the registry purge: err = %v, want ErrVersionRemoved", err)
	}
}

// holdClaim publishes version with a store callback that blocks until release
// is closed, and returns once the claim is held.
func (f fixture) holdClaim(t *testing.T, registryID, version, digest string, release chan struct{}) <-chan error {
	t.Helper()
	held := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := f.store.PublishVersion(context.Background(), f.tenant, registryID, ns, name, sys, versionWithDigest(version, digest), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
		done <- err
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("claim was not held: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the claim")
	}
	return done
}

func (f fixture) backdatePending(t *testing.T, registryID string, d time.Duration) {
	t.Helper()
	for _, table := range []string{"terraform_module_package_versions", "terraform_provider_versions"} {
		if _, err := f.db.NewRaw(`UPDATE `+table+` SET pending_since = pending_since - make_interval(secs => ?) WHERE state = 'pending' AND registry_id = ?`,
			d.Seconds(), registryID).Exec(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

// The reaper lists only stale pending claims, never ready, removed or purged
// rows, deletes the claim, the module row it alone kept and only the objects
// nothing else references, and the upload that owned it ends with a lost
// claim.
func TestReaper_Module_ReapsOnlyStalePending(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "ready")
	f.publish(t, f.a, "1.1.0", "removed")
	f.publish(t, f.a, "1.2.0", "purged")
	for _, v := range []string{"1.1.0", "1.2.0"} {
		if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, v, "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.2.0", "admin", nil); err != nil {
		t.Fatal(err)
	}

	// A claim of a module with no other version, holding content "ready" also
	// held by a live row.
	release := make(chan struct{})
	other := "other"
	done := make(chan error, 1)
	held := make(chan struct{})
	go func() {
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, "acme", other, sys, versionWithDigest("1.0.0", "ready"), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
		done <- err
	}()
	<-held
	f.backdatePending(t, f.a, time.Hour)

	if claims, err := f.store.ListStalePending(ctx, time.Now().Add(-2*time.Hour), 10); err != nil {
		t.Fatal(err)
	} else {
		for _, c := range claims {
			if c.RegistryID == f.a {
				t.Fatalf("a claim only an hour old was listed as 2h stale: %+v", c)
			}
		}
	}
	claims, err := f.store.ListStalePending(ctx, time.Now().Add(-time.Minute), 1000)
	if err != nil {
		t.Fatal(err)
	}
	var mine []terraformpackage.PendingClaim
	for _, c := range claims {
		if c.TenantID == f.tenant {
			mine = append(mine, c)
		}
	}
	if len(mine) != 1 || mine[0].Name != "acme/other/aws" || mine[0].Version != "1.0.0" {
		t.Fatalf("stale claims of the tenant = %+v, want only the held upload", mine)
	}

	var deleted []string
	// A claim that is not yet stale is left alone.
	if reaped, err := f.store.ReapPending(ctx, mine[0], time.Now().Add(-48*time.Hour), collect(&deleted)); err != nil || reaped {
		t.Fatalf("ReapPending of a fresh claim = %v, %v; want false", reaped, err)
	}
	reaped, err := f.store.ReapPending(ctx, mine[0], time.Now().Add(-time.Minute), collect(&deleted))
	if err != nil || !reaped {
		t.Fatalf("ReapPending = %v, %v", reaped, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("the reaper deleted %v, which a live row still references", deleted)
	}
	if reaped, err := f.store.ReapPending(ctx, mine[0], time.Now().Add(-time.Minute), collect(&deleted)); err != nil || reaped {
		t.Fatalf("second ReapPending = %v, %v; want false", reaped, err)
	}
	close(release)
	if err := <-done; !errors.Is(err, terraformpackage.ErrClaimLost) {
		t.Fatalf("the reaped upload ended with %v, want ErrClaimLost", err)
	}
	var rows int
	if err := f.db.NewSelect().TableExpr("terraform_module_packages").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Where("name = ?", other).Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("module rows left by the reaped claim = %d, %v", rows, err)
	}

	// The ready, removed and purged rows are untouched, and the claim's own
	// object (nobody else holds it) is deleted.
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0"); err != nil {
		t.Fatalf("the ready version: %v", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "1.1.0", time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("the removed version: %v", err)
	}
	if _, _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, ns, name, sys, "1.2.0", time.Now().Add(-time.Hour)); !errors.Is(err, terraformpackage.ErrPurged) {
		t.Fatalf("the purged version: err = %v, want ErrPurged", err)
	}

	// A stale claim that owns its object loses it with the claim.
	release = make(chan struct{})
	done2 := f.holdClaim(t, f.a, "3.0.0", "only-the-claim", release)
	f.backdatePending(t, f.a, time.Hour)
	claims, err = f.store.ListStalePending(ctx, time.Now().Add(-time.Minute), 1000)
	if err != nil {
		t.Fatal(err)
	}
	deleted = nil
	for _, c := range claims {
		if c.TenantID != f.tenant {
			continue
		}
		if reaped, err := f.store.ReapPending(ctx, c, time.Now().Add(-time.Minute), collect(&deleted)); err != nil || !reaped {
			t.Fatalf("ReapPending = %v, %v", reaped, err)
		}
	}
	if len(deleted) != 1 || deleted[0] != terraformpackage.BlobKey(f.a, "only-the-claim") {
		t.Fatalf("the reaper deleted %v, want the claim's own object", deleted)
	}
	close(release)
	if err := <-done2; !errors.Is(err, terraformpackage.ErrClaimLost) {
		t.Fatalf("the reaped upload ended with %v, want ErrClaimLost", err)
	}
	// The version is free again.
	f.publish(t, f.a, "3.0.0", "again")
}

// A claim waits for a purge's content delete to finish: it cannot reference
// content that is being deleted and then lose it.
func TestRemoval_Module_ClaimWaitsForContentDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "shared")
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	deleting, release := make(chan struct{}), make(chan struct{})
	purgeDone := make(chan error, 1)
	go func() {
		_, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", func(context.Context, []string) error {
			close(deleting)
			<-release
			return nil
		})
		purgeDone <- err
	}()
	<-deleting

	var claimed atomic.Bool
	claimDone := make(chan error, 1)
	go func() {
		_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest("1.1.0", "shared"), func(context.Context) error {
			claimed.Store(true)
			return nil
		})
		claimDone <- err
	}()
	time.Sleep(300 * time.Millisecond)
	if claimed.Load() {
		t.Fatal("an upload claimed while a purge was deleting content")
	}
	close(release)
	if err := <-purgeDone; err != nil {
		t.Fatal(err)
	}
	if err := <-claimDone; err != nil {
		t.Fatalf("the upload after the purge: %v", err)
	}
	if !claimed.Load() {
		t.Fatal("the upload never wrote its content after the purge")
	}
}

// Removals racing uploads of the same release: exactly one upload wins, the
// release ends removed with a tombstone, and no upload gets past it.
func TestRemoval_Module_ConcurrentRemovalAndPublish(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "d1")

	var wg sync.WaitGroup
	var published atomic.Int32
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest("2.0.0", "d2"), ok)
			switch {
			case err == nil:
				published.Add(1)
			case errors.Is(err, terraformpackage.ErrVersionExists), errors.Is(err, terraformpackage.ErrVersionPending),
				errors.Is(err, terraformpackage.ErrVersionRemoved):
			default:
				t.Errorf("publish: unexpected error %v", err)
			}
		}()
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				_, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "v2.0.0+x", "admin", "")
				if err == nil {
					return
				}
				if !errors.Is(err, terraformpackage.ErrNotFound) {
					t.Errorf("remove: unexpected error %v", err)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	if published.Load() != 1 {
		t.Fatalf("published = %d, want exactly one upload to win", published.Load())
	}
	if kind, found := f.tombstone(t, f.a, moduleName, "2.0.0"); !found || kind != tombstones.KindRemoved {
		t.Fatalf("tombstone = %q, %v; want removed", kind, found)
	}
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, ns, name, sys, "2.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("the removed release is readable: %v", err)
	}
	if _, _, err := f.store.PublishVersion(ctx, f.tenant, f.a, ns, name, sys, versionWithDigest("2.0.0", "d3"), ok); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
		t.Fatalf("publish after the race: err = %v, want ErrVersionRemoved", err)
	}
}

// Content is shared between a module archive and provider objects of one
// registry: purging one must not delete an object the other still holds.
func TestRemoval_SharedObjectsAcrossModulesAndProviders(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.publish(t, f.a, "1.0.0", "aa") // the provider's linux zip has digest "aa" too
	pv := testProviderVersion("1.0.0")
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", pv, ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.providers.RemoveProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}

	var deleted []string
	if _, _, err := f.providers.PurgeProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0", "admin", collect(&deleted)); err != nil {
		t.Fatal(err)
	}
	want := sorted([]string{terraformpackage.BlobKey(f.a, "bb"), terraformpackage.BlobKey(f.a, "g"), terraformpackage.BlobKey(f.a, "s")})
	if got := sorted(deleted); len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("provider purge deleted %v, want %v (the zip a module archive shares stays)", got, want)
	}

	// The other way round: the module's purge keeps an object a live provider
	// version holds.
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("2.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", ""); err != nil {
		t.Fatal(err)
	}
	deleted = nil
	if _, _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, ns, name, sys, "1.0.0", "admin", collect(&deleted)); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Fatalf("module purge deleted %v, which a published provider version references", deleted)
	}
}

// Provider versions are removed whole, with every platform, and the removal,
// restore and purge follow the module rules.
func TestRemoval_Provider_Lifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion(v), ok); err != nil {
			t.Fatal(err)
		}
	}
	const providerName = "acme/random"

	if _, _, err := f.providers.RemoveProviderVersion(ctx, uuid.NewString(), f.a, ns, "random", "1.0.0", "x", ""); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("remove through another tenant: err = %v, want ErrNotFound", err)
	}
	_, removed, err := f.providers.RemoveProviderVersion(ctx, f.tenant, f.a, ns, "random", "v1.0.0+build", "admin", "recalled")
	if err != nil || removed.State != terraformpackage.StateRemoved || len(removed.Packages) != 2 {
		t.Fatalf("RemoveProviderVersion = %+v, %v; want both platforms", removed, err)
	}
	if _, err := f.providers.GetProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("GetProviderVersion of a removed version: err = %v, want ErrNotFound", err)
	}
	_, vs, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random")
	if err != nil || len(vs) != 1 || vs[0].VersionKey != "1.1.0" {
		t.Fatalf("ListProviderVersions = %+v, %v; want only 1.1.0", vs, err)
	}
	if kind, found := f.tombstone(t, f.a, providerName, "1.0.0"); !found || kind != tombstones.KindRemoved {
		t.Fatalf("tombstone = %q, %v; want removed", kind, found)
	}
	for _, spelling := range []string{"1.0.0", "v1.0.0", "1.0.0+meta"} {
		if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion(spelling), ok); !errors.Is(err, terraformpackage.ErrVersionRemoved) {
			t.Errorf("publish %s over a removed version: err = %v, want ErrVersionRemoved", spelling, err)
		}
	}

	// Restore within retention, refused after it.
	if _, _, err := f.providers.RestoreProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0", time.Now().Add(time.Hour)); !errors.Is(err, terraformpackage.ErrRetentionEnded) {
		t.Fatalf("restore past retention: err = %v, want ErrRetentionEnded", err)
	}
	restored, err := func() (terraformpackage.ProviderVersion, error) {
		_, v, err := f.providers.RestoreProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0", time.Now().Add(-time.Hour))
		return v, err
	}()
	if err != nil || restored.State != terraformpackage.StateReady || len(restored.Packages) != 2 {
		t.Fatalf("restore = %+v, %v", restored, err)
	}
	if _, found := f.tombstone(t, f.a, providerName, "1.0.0"); found {
		t.Fatal("the removed tombstone survived a restore")
	}

	// Removing the provider removes every ready version; purge keeps the
	// tombstone and deletes the objects.
	_, all, err := f.providers.RemoveProvider(ctx, f.tenant, f.a, ns, "random", "admin", "")
	if err != nil || len(all) != 2 {
		t.Fatalf("RemoveProvider = %+v, %v", all, err)
	}
	if _, _, err := f.providers.ListProviderVersions(ctx, f.tenant, f.a, ns, "random"); !errors.Is(err, terraformpackage.ErrNotFound) {
		t.Fatalf("ListProviderVersions with nothing published: err = %v", err)
	}
	var deleted []string
	_, purged, err := f.providers.PurgeProvider(ctx, f.tenant, f.a, ns, "random", "admin", collect(&deleted))
	if err != nil || len(purged) != 2 {
		t.Fatalf("PurgeProvider = %+v, %v", purged, err)
	}
	// Both versions share every digest, so each object is deleted once.
	if got := sorted(deleted); len(got) != 4 {
		t.Fatalf("deleted = %v, want the zips, SHA256SUMS and signature once each", got)
	}
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if kind, found := f.tombstone(t, f.a, providerName, v); !found || kind != tombstones.KindPurged {
			t.Errorf("tombstone %s = %q, %v; want purged", v, kind, found)
		}
	}
	if _, _, err := f.providers.RestoreProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, terraformpackage.ErrPurged) {
		t.Fatalf("restore of a purged version: err = %v, want ErrPurged", err)
	}
	if p, err := f.providers.AllVersionsPurged(ctx, f.tenant, ns, "random"); err != nil || !p {
		t.Fatalf("AllVersionsPurged = %v, %v; want true", p, err)
	}
	if _, err := f.providers.DeleteRegistryRows(ctx, f.tenant, f.a); err != nil {
		t.Fatal(err)
	}
	if _, found := f.tombstone(t, f.a, providerName, "1.0.0"); !found {
		t.Fatal("the registry purge deleted the provider tombstone")
	}
}

// The reaper deletes a stale provider claim with its platform rows and the
// objects only it held, and leaves objects a live version holds.
func TestReaper_Provider_ReapsStaleClaim(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", testProviderVersion("1.0.0"), ok); err != nil {
		t.Fatal(err)
	}
	pv := testProviderVersion("2.0.0")
	pv.ShasumsDigest = "s2"
	pv.Packages[0].SHA256 = "aa" // held by the live 1.0.0, too
	pv.Packages[1].SHA256 = "only"

	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := f.providers.PublishProviderVersion(ctx, f.tenant, f.a, ns, "random", pv, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
		done <- err
	}()
	<-held
	f.backdatePending(t, f.a, time.Hour)

	claims, err := f.providers.ListStalePending(ctx, time.Now().Add(-time.Minute), 1000)
	if err != nil {
		t.Fatal(err)
	}
	var mine []terraformpackage.PendingClaim
	for _, c := range claims {
		if c.TenantID == f.tenant {
			mine = append(mine, c)
		}
	}
	if len(mine) != 1 || mine[0].Name != "acme/random" || mine[0].Version != "2.0.0" {
		t.Fatalf("stale claims = %+v", mine)
	}
	var deleted []string
	if reaped, err := f.providers.ReapPending(ctx, mine[0], time.Now().Add(-time.Minute), collect(&deleted)); err != nil || !reaped {
		t.Fatalf("ReapPending = %v, %v", reaped, err)
	}
	if got, want := sorted(deleted), sorted([]string{terraformpackage.BlobKey(f.a, "only"), terraformpackage.BlobKey(f.a, "s2")}); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("deleted = %v, want %v", got, want)
	}
	var rows int
	if err := f.db.NewSelect().TableExpr("terraform_provider_packages").ColumnExpr("count(*)").Where("registry_id = ?", f.a).Where("sha256 = ?", "only").Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("platform rows of the reaped claim = %d, %v", rows, err)
	}
	close(release)
	if err := <-done; !errors.Is(err, terraformpackage.ErrClaimLost) {
		t.Fatalf("the reaped upload ended with %v, want ErrClaimLost", err)
	}
	if _, err := f.providers.GetProviderVersion(ctx, f.tenant, f.a, ns, "random", "1.0.0"); err != nil {
		t.Fatalf("the live version: %v", err)
	}
}
