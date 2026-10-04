package postgres_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

func ref(name, version, arch string) aptpackage.Ref {
	return aptpackage.Ref{Name: name, Version: version, Arch: arch}
}

func generation(t *testing.T, f fixture, registry, suite string) int64 {
	t.Helper()
	s, err := f.store.GetSuite(context.Background(), f.tenant, registry, suite)
	if err != nil {
		t.Fatalf("GetSuite %s: %v", suite, err)
	}
	return s.Generation
}

func tombstoneKind(t *testing.T, f fixture, registry, name string) (tombstones.Kind, bool) {
	t.Helper()
	page, err := tombstonespg.New(f.database).List(context.Background(), f.tenant, registry, tombstones.Filter{Name: name})
	if err != nil {
		t.Fatalf("list tombstones: %v", err)
	}
	if len(page.Records) == 0 {
		return "", false
	}
	return page.Records[0].Kind, true
}

func TestRemovePackage_UnlistsItEverywhereAndTombstonesIt(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.registry, "testing", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.registry, "stable", "main", pkg(t, "keep", "1.0", "amd64"))
	stable, testing0 := generation(t, f, f.registry, "stable"), generation(t, f, f.registry, "testing")

	got, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-1", "amd64"), "user-admin", "unsafe")
	if err != nil {
		t.Fatalf("RemovePackage: %v", err)
	}
	if got.State() != aptpackage.StateRemoved || got.RemovedBy != "user-admin" {
		t.Errorf("removed package = %+v", got)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("GetPackage of a removed package = %v, want ErrNotFound", err)
	}
	for _, suite := range []string{"stable", "testing"} {
		listed, _ := f.store.ListListed(ctx, f.tenant, f.registry, suite)
		for _, l := range listed {
			if l.Name == "tool" {
				t.Errorf("%s still lists %s", suite, l.Name)
			}
		}
	}
	if generation(t, f, f.registry, "stable") != stable+1 || generation(t, f, f.registry, "testing") != testing0+1 {
		t.Errorf("a removal grows the change counter of every suite that listed the package once")
	}
	if kind, ok := tombstoneKind(t, f, f.registry, "tool"); !ok || kind != tombstones.KindRemoved {
		t.Errorf("tombstone = %q %v, want removed", kind, ok)
	}
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64")); !errors.Is(err, aptpackage.ErrPackageRemoved) {
		t.Errorf("publishing the removed package again = %v, want ErrPackageRemoved", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-1", "amd64"), "user-admin", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("removing a removed package = %v, want ErrNotFound", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable"); len(l) != 1 || l[0].Name != "keep" {
		t.Errorf("the other package was touched: %v", names(l))
	}
}

func TestRemovePackage_FindsTheVersionByItsCanonicalSpelling(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	publish(t, f, f.registry, "stable", "main", pkg(t, "epoch", "1:2.0-1", "amd64"))

	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "0:1.00-1", "amd64"), "u", ""); err != nil {
		t.Errorf("a spelling variant of the version should name the package: %v", err)
	}
	// The epoch is part of the version: leaving it out names another package.
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("epoch", "2.0-1", "amd64"), "u", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("a version without its epoch = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("epoch", "1:2.0-1", "arm64"), "u", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("another architecture = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("epoch", "not a version", "amd64"), "u", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("an invalid version = %v, want ErrNotFound", err)
	}
}

func TestRemovePackage_IsScopedByRegistryAndTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	r := ref("tool", "1.0-1", "amd64")
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.second, r, "u", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("another registry of the tenant = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.otherTenant, f.registry, r, "u", ""); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("another tenant = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); err != nil {
		t.Errorf("the package was removed by a foreign call: %v", err)
	}
	if _, ok := tombstoneKind(t, f, f.registry, "tool"); ok {
		t.Error("a foreign call left a tombstone")
	}
}

func TestRestorePackage_WithinRetention(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	r := ref("tool", "1.0-1", "amd64")

	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour)); !errors.Is(err, aptpackage.ErrNotRemoved) {
		t.Fatalf("restoring a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "u", ""); err != nil {
		t.Fatal(err)
	}
	before := generation(t, f, f.registry, "stable")

	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(time.Hour)); !errors.Is(err, aptpackage.ErrRetentionEnded) {
		t.Fatalf("restoring past the retention = %v, want ErrRetentionEnded", err)
	}
	got, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RestorePackage: %v", err)
	}
	if got.State() != aptpackage.StateReady || got.RemovedBy != "" {
		t.Errorf("restored package = %+v", got)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); err != nil {
		t.Errorf("a restored package is served again: %v", err)
	}
	if l, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable"); len(l) != 1 {
		t.Errorf("a restored package is listed again: %v", names(l))
	}
	if generation(t, f, f.registry, "stable") != before+1 {
		t.Error("a restore grows the change counter of the suite")
	}
	if _, ok := tombstoneKind(t, f, f.registry, "tool"); ok {
		t.Error("a restore clears the removal tombstone")
	}
}

func TestRestorePackage_KeepsOneVersionListed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	t.Run("a newer version was published meanwhile", func(t *testing.T) {
		publish(t, f, f.registry, "stable", "main", pkg(t, "up", "1.0", "amd64"))
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("up", "1.0", "amd64"), "u", ""); err != nil {
			t.Fatal(err)
		}
		// A removed version does not block a lower one, and a higher one does
		// not supersede it, because it is not listed.
		publish(t, f, f.registry, "stable", "main", pkg(t, "up", "2.0", "amd64"))
		if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("up", "1.0", "amd64"), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		var listed []string
		l, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
		for _, p := range l {
			if p.Name == "up" {
				listed = append(listed, p.Version)
			}
		}
		if !slices.Equal(listed, []string{"2.0"}) {
			t.Errorf("the suite lists %v, want only the newer 2.0", listed)
		}
		// The restored version is superseded, not removed: still served.
		if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "up", "1.0", "amd64"); err != nil {
			t.Errorf("the restored version is not served: %v", err)
		}
	})
	t.Run("an older version was published meanwhile", func(t *testing.T) {
		publish(t, f, f.registry, "stable", "main", pkg(t, "down", "2.0", "amd64"))
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("down", "2.0", "amd64"), "u", ""); err != nil {
			t.Fatal(err)
		}
		publish(t, f, f.registry, "stable", "main", pkg(t, "down", "1.0", "amd64"))
		if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("down", "2.0", "amd64"), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		var listed []string
		l, _ := f.store.ListListed(ctx, f.tenant, f.registry, "stable")
		for _, p := range l {
			if p.Name == "down" {
				listed = append(listed, p.Version)
			}
		}
		if !slices.Equal(listed, []string{"2.0"}) {
			t.Errorf("the suite lists %v, want only the restored 2.0", listed)
		}
	})
}

func TestPurgePackage_DeletesTheFileAndKeepsTheTombstone(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p, _ := publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	r := ref("tool", "1.0-1", "amd64")

	var deleted []string
	del := func(_ context.Context, keys []string) error {
		deleted = append(deleted, keys...)
		return nil
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "u", del); !errors.Is(err, aptpackage.ErrNotRemoved) {
		t.Fatalf("purging a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.second, r, "u", del); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Fatalf("purging in another registry = %v, want ErrNotFound", err)
	}
	if purged, _ := f.store.AllVersionsPurged(ctx, f.tenant, "tool"); purged {
		t.Error("a published package counts as purged")
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "u", ""); err != nil {
		t.Fatal(err)
	}
	if purged, _ := f.store.AllVersionsPurged(ctx, f.tenant, "tool"); purged {
		t.Error("a removed package that can be restored counts as purged")
	}
	got, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "u", del)
	if err != nil {
		t.Fatalf("PurgePackage: %v", err)
	}
	if got.State() != aptpackage.StatePurged {
		t.Errorf("state = %s", got.State())
	}
	if want := []string{aptpackage.PoolKey(f.registry, p.SHA256)}; !slices.Equal(deleted, want) {
		t.Errorf("deleted = %v, want %v", deleted, want)
	}
	if kind, _ := tombstoneKind(t, f, f.registry, "tool"); kind != tombstones.KindPurged {
		t.Errorf("tombstone kind = %q, want purged", kind)
	}
	if purged, _ := f.store.AllVersionsPurged(ctx, f.tenant, "tool"); !purged {
		t.Error("a purged package does not count as purged")
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour)); !errors.Is(err, aptpackage.ErrPurged) {
		t.Errorf("restoring a purged package = %v, want ErrPurged", err)
	}
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64")); !errors.Is(err, aptpackage.ErrPackageRemoved) {
		t.Errorf("publishing a purged package = %v, want ErrPackageRemoved", err)
	}

	// A purge is repeatable, which retries a delete that failed.
	deleted = nil
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "u", del); err != nil {
		t.Fatalf("repeated purge: %v", err)
	}
	if len(deleted) != 1 {
		t.Errorf("the repeated purge deleted %v", deleted)
	}
}

func TestPurgePackage_RetriesAFailedDelete(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	r := ref("tool", "1.0-1", "amd64")
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "u", ""); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("storage is down")
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "u", func(context.Context, []string) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("purge with a failing delete = %v, want the delete's error", err)
	}
	// The package is purged all the same: the file is the part left to retry.
	calls := 0
	got, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "u", func(context.Context, []string) error { calls++; return nil })
	if err != nil || calls != 1 || got.State() != aptpackage.StatePurged {
		t.Fatalf("retry = %v calls %d state %s", err, calls, got.State())
	}
}

func TestPurgePackage_KeepsAFileAnotherPackageStillUses(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := pkg(t, "tool-a", "1.0", "amd64")
	b := pkg(t, "tool-b", "1.0", "amd64")
	b.SHA256 = a.SHA256
	publish(t, f, f.registry, "stable", "main", a)
	publish(t, f, f.registry, "stable", "main", b)
	for _, r := range []aptpackage.Ref{ref("tool-a", "1.0", "amd64"), ref("tool-b", "1.0", "amd64")} {
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "u", ""); err != nil {
			t.Fatal(err)
		}
	}
	var deleted []string
	del := func(_ context.Context, keys []string) error { deleted = append(deleted, keys...); return nil }
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool-a", "1.0", "amd64"), "u", del); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a file a removed package still uses was deleted: %v", deleted)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool-b", "1.0", "amd64"), "u", del); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 {
		t.Fatalf("the last purge deleted %v, want the shared file", deleted)
	}
}

func TestReapPool_DeletesOnlyFilesNothingReferences(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	live, _ := publish(t, f, f.registry, "stable", "main", pkg(t, "live", "1.0", "amd64"))
	removed, _ := publish(t, f, f.registry, "stable", "main", pkg(t, "gone", "1.0", "amd64"))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("gone", "1.0", "amd64"), "u", ""); err != nil {
		t.Fatal(err)
	}
	purged, _ := publish(t, f, f.registry, "stable", "main", pkg(t, "purged", "1.0", "amd64"))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("purged", "1.0", "amd64"), "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("purged", "1.0", "amd64"), "u", nil); err != nil {
		t.Fatal(err)
	}
	// A package of another registry with the same digest does not protect it.
	foreign := pkg(t, "foreign", "1.0", "amd64")
	foreign.SHA256 = "orphan"
	if _, _, err := f.store.PublishPackage(ctx, f.tenant, f.second, "stable", "main", foreign); err != nil {
		t.Fatal(err)
	}

	var deleted []string
	n, err := f.store.ReapPool(ctx, f.tenant, f.registry, []string{live.SHA256, removed.SHA256, purged.SHA256, "orphan"},
		func(_ context.Context, keys []string) error { deleted = append(deleted, keys...); return nil })
	if err != nil {
		t.Fatalf("ReapPool: %v", err)
	}
	want := []string{aptpackage.PoolKey(f.registry, purged.SHA256), aptpackage.PoolKey(f.registry, "orphan")}
	slices.Sort(deleted)
	slices.Sort(want)
	if n != 2 || !slices.Equal(deleted, want) {
		t.Errorf("deleted %d %v, want %v", n, deleted, want)
	}
	if n, err := f.store.ReapPool(ctx, f.tenant, f.registry, nil, nil); err != nil || n != 0 {
		t.Errorf("an empty candidate list = %d %v", n, err)
	}
}

func TestPublishPackageChecked_RefusesAFileACleanupDeleted(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-1", "amd64")

	gone := func(context.Context) (bool, error) { return false, nil }
	if _, _, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, "stable", "main", p, gone); !errors.Is(err, aptpackage.ErrBlobMissing) {
		t.Fatalf("publish without the file = %v, want ErrBlobMissing", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, "tool", "1.0-1", "amd64"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("a refused publish left a package: %v", err)
	}
	here := func(context.Context) (bool, error) { return true, nil }
	if _, _, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, "stable", "main", p, here); err != nil {
		t.Fatalf("publish with the file: %v", err)
	}
}

// A publish that checks for its file while a cleanup holds the content lock
// waits for the cleanup and then sees the file gone, so a cleanup never leaves
// a listed package without its file.
func TestPublishPackageChecked_WaitsForACleanupInProgress(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-1", "amd64")
	var fileExists atomic.Bool
	fileExists.Store(true)

	started, release := make(chan struct{}), make(chan struct{})
	reaped := make(chan error, 1)
	go func() {
		_, err := f.store.ReapPool(ctx, f.tenant, f.registry, []string{p.SHA256}, func(context.Context, []string) error {
			close(started)
			<-release
			fileExists.Store(false)
			return nil
		})
		reaped <- err
	}()
	<-started

	published := make(chan error, 1)
	go func() {
		_, _, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, "stable", "main", p,
			func(context.Context) (bool, error) { return fileExists.Load(), nil })
		published <- err
	}()
	select {
	case err := <-published:
		t.Fatalf("the publish did not wait for the cleanup: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-reaped; err != nil {
		t.Fatal(err)
	}
	if err := <-published; !errors.Is(err, aptpackage.ErrBlobMissing) {
		t.Fatalf("publish after the cleanup = %v, want ErrBlobMissing", err)
	}
}

func TestListPoolRegistries_ListsHostedAptRegistriesInIDOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var all []aptpackage.PoolRegistry
	after := ""
	for {
		page, err := f.store.ListPoolRegistries(ctx, after, 2)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page...)
		if len(page) < 2 {
			break
		}
		after = page[len(page)-1].RegistryID
	}
	found := map[string]string{}
	for i, r := range all {
		found[r.RegistryID] = r.TenantID
		if i > 0 && all[i-1].RegistryID >= r.RegistryID {
			t.Fatalf("registries are not in id order: %s then %s", all[i-1].RegistryID, r.RegistryID)
		}
	}
	for id, tenant := range map[string]string{f.registry: f.tenant, f.second: f.tenant, f.other: f.otherTenant} {
		if found[id] != tenant {
			t.Errorf("registry %s of tenant %s is missing or has tenant %q", id, tenant, found[id])
		}
	}
}

func TestDeleteRegistryRows_KeepsTheTombstones(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, "stable", "main", pkg(t, "tool", "1.0-1", "amd64"))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-1", "amd64"), "u", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil {
		t.Fatal(err)
	}
	if _, ok := tombstoneKind(t, f, f.registry, "tool"); !ok {
		t.Error("the tombstone went with the package rows")
	}
	if _, err := f.store.GetSuite(ctx, f.tenant, f.registry, "stable"); !errors.Is(err, aptpackage.ErrNotFound) {
		t.Errorf("the suite survived: %v", err)
	}
}
