package postgres_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

func ref(name, version string) apkpackage.Ref { return apkpackage.Ref{Name: name, Version: version} }

func pref(name, version, arch string) apkpackage.PackageRef {
	return apkpackage.PackageRef{Name: name, Version: version, Arch: arch}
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
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain, v320Main)
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "aarch64"), edgeMainAA)
	publish(t, f, f.registry, pkg(t, "keep", "1.0-r0", "x86_64"), edgeMain)
	main0, v3200, aa0 := generation(t, f, f.registry, edgeMain), generation(t, f, f.registry, v320Main), generation(t, f, f.registry, edgeMainAA)

	got, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-r0"), "user-admin", "unsafe")
	if err != nil {
		t.Fatalf("RemovePackage: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("removed %d packages, want both architectures", len(got))
	}
	for _, p := range got {
		if p.State() != apkpackage.StateRemoved || p.RemovedBy != "user-admin" {
			t.Errorf("removed package = %+v", p)
		}
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, pref("tool", "1.0-r0", "x86_64")); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("GetPackage of a removed package = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetListedPackage(ctx, f.tenant, f.registry, edgeMain, "tool", "1.0-r0"); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("GetListedPackage of a removed package = %v, want ErrNotFound", err)
	}
	for _, r := range []apkpackage.RepoRef{edgeMain, v320Main, edgeMainAA} {
		for _, l := range mustList(t, f, r) {
			if l.Name == "tool" {
				t.Errorf("%s still lists %s", r, l.Name)
			}
		}
	}
	if generation(t, f, f.registry, edgeMain) != main0+1 || generation(t, f, f.registry, v320Main) != v3200+1 ||
		generation(t, f, f.registry, edgeMainAA) != aa0+1 {
		t.Error("a removal grows the change counter of every repository that listed the package once")
	}
	if kind, ok := tombstoneKind(t, f, f.registry, "tool"); !ok || kind != tombstones.KindRemoved {
		t.Errorf("tombstone = %q %v, want removed", kind, ok)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", "1.0-r0", "x86_64")); !errors.Is(err, apkpackage.ErrPackageRemoved) {
		t.Errorf("publishing the removed package again = %v, want ErrPackageRemoved", err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", "1.0-r1", "x86_64")); err != nil {
		t.Errorf("another version of the name should publish: %v", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-r0"), "user-admin", ""); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("removing a removed package = %v, want ErrNotFound", err)
	}
	if l := mustList(t, f, edgeMain); len(l) != 2 {
		t.Errorf("edge/main lists %v, want keep and tool-1.0-r1", names(l))
	}
}

func mustList(t *testing.T, f fixture, r apkpackage.RepoRef) []apkpackage.Package {
	t.Helper()
	l, err := f.store.ListListed(context.Background(), f.tenant, f.registry, r)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRemovePackage_FindsTheVersionByItsCanonicalSpelling(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0"), "u", ""); err != nil {
		t.Errorf("an omitted -r0 should name the package: %v", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "not a version"), "u", ""); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("an invalid version = %v, want ErrNotFound", err)
	}
}

func TestRemovePackage_IsScopedByRegistryAndTenant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	r := ref("tool", "1.0-r0")
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.second, r, "u", ""); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another registry of the tenant = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.otherTenant, f.registry, r, "u", ""); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("another tenant = %v, want ErrNotFound", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.registry, pref("tool", "1.0-r0", "x86_64")); err != nil {
		t.Errorf("the package was removed by a foreign call: %v", err)
	}
	if _, ok := tombstoneKind(t, f, f.registry, "tool"); ok {
		t.Error("a foreign call left a tombstone")
	}
}

func TestRestorePackage_WithinRetention(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	r := ref("tool", "1.0-r0")

	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour)); !errors.Is(err, apkpackage.ErrNotRemoved) {
		t.Errorf("restoring a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("ghost", "1.0-r0"), time.Now().Add(-time.Hour)); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("restoring an unknown package = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "admin", "oops"); err != nil {
		t.Fatal(err)
	}
	gen := generation(t, f, f.registry, edgeMain)
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(time.Hour)); !errors.Is(err, apkpackage.ErrRetentionEnded) {
		t.Errorf("restoring past retention = %v, want ErrRetentionEnded", err)
	}
	got, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour))
	if err != nil || len(got) != 1 || got[0].State() != apkpackage.StateReady || got[0].RemovedBy != "" {
		t.Fatalf("RestorePackage = %+v, %v", got, err)
	}
	if l := mustList(t, f, edgeMain); len(l) != 1 {
		t.Errorf("restored package is not listed again: %v", names(l))
	}
	if generation(t, f, f.registry, edgeMain) != gen+1 {
		t.Error("a restore grows the change counter")
	}
	if _, ok := tombstoneKind(t, f, f.registry, "tool"); ok {
		t.Error("the removal tombstone survived the restore")
	}
	if _, err := f.store.GetListedPackage(ctx, f.tenant, f.registry, edgeMain, "tool", "1.0-r0"); err != nil {
		t.Errorf("restored package is not served: %v", err)
	}
}

func TestPurgePackage_DeletesTheFileAndKeepsTheTombstone(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-r0", "x86_64")
	publish(t, f, f.registry, p, edgeMain)
	r := ref("tool", "1.0-r0")
	var deleted []string
	del := func(_ context.Context, keys []string) error {
		deleted = append(deleted, keys...)
		return nil
	}

	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "admin", del); !errors.Is(err, apkpackage.ErrNotRemoved) {
		t.Fatalf("purging a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "admin", ""); err != nil {
		t.Fatal(err)
	}
	got, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "admin", del)
	if err != nil || len(got) != 1 || got[0].State() != apkpackage.StatePurged {
		t.Fatalf("PurgePackage = %+v, %v", got, err)
	}
	if want := []string{apkpackage.PoolKey(f.registry, p.SHA256)}; !slices.Equal(deleted, want) {
		t.Errorf("deleted = %v, want %v", deleted, want)
	}
	if kind, ok := tombstoneKind(t, f, f.registry, "tool"); !ok || kind != tombstones.KindPurged {
		t.Errorf("tombstone = %q %v, want purged", kind, ok)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, r, time.Now().Add(-time.Hour)); !errors.Is(err, apkpackage.ErrPurged) {
		t.Errorf("restoring a purged package = %v, want ErrPurged", err)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, p); !errors.Is(err, apkpackage.ErrPackageRemoved) {
		t.Errorf("publishing a purged package = %v, want ErrPackageRemoved", err)
	}
	// Purging again repeats the delete.
	deleted = nil
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "admin", del); err != nil || len(deleted) != 1 {
		t.Errorf("second purge = %v, deleted %v", err, deleted)
	}
}

func TestPurgePackage_RetriesAFailedDelete(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	r := ref("tool", "1.0-r0")
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, r, "admin", ""); err != nil {
		t.Fatal(err)
	}
	fail := func(context.Context, []string) error { return errors.New("storage down") }
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "admin", fail); err == nil {
		t.Fatal("a failing delete was not reported")
	}
	var deleted []string
	got, err := f.store.PurgePackage(ctx, f.tenant, f.registry, r, "admin", func(_ context.Context, keys []string) error {
		deleted = keys
		return nil
	})
	if err != nil || got[0].State() != apkpackage.StatePurged || len(deleted) != 1 {
		t.Errorf("retry = %+v, %v, deleted %v", got, err, deleted)
	}
}

func TestPurgePackage_KeepsAFileAnotherPackageStillUses(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a, b := pkg(t, "one", "1.0-r0", "x86_64"), pkg(t, "two", "1.0-r0", "x86_64")
	b.SHA256 = a.SHA256
	publish(t, f, f.registry, a, edgeMain)
	publish(t, f, f.registry, b, edgeMain)
	var deleted []string
	del := func(_ context.Context, keys []string) error {
		deleted = append(deleted, keys...)
		return nil
	}
	for _, n := range []string{"one", "two"} {
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref(n, "1.0-r0"), "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("one", "1.0-r0"), "admin", del); err != nil || len(deleted) != 0 {
		t.Fatalf("purge while shared = %v, deleted %v", err, deleted)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("two", "1.0-r0"), "admin", del); err != nil || len(deleted) != 1 {
		t.Errorf("purge of the last user = %v, deleted %v", err, deleted)
	}
}

func TestReapPool_DeletesOnlyFilesNothingReferences(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ready, removed, purged := pkg(t, "ready", "1.0-r0", "x86_64"), pkg(t, "removed", "1.0-r0", "x86_64"), pkg(t, "purged", "1.0-r0", "x86_64")
	for _, p := range []apkpackage.Package{ready, removed, purged} {
		publish(t, f, f.registry, p, edgeMain)
	}
	for _, n := range []string{"removed", "purged"} {
		if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref(n, "1.0-r0"), "admin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("purged", "1.0-r0"), "admin", nil); err != nil {
		t.Fatal(err)
	}
	var deleted []string
	n, err := f.store.ReapPool(ctx, f.tenant, f.registry,
		[]string{ready.SHA256, removed.SHA256, purged.SHA256, "orphan"},
		func(_ context.Context, keys []string) error {
			deleted = keys
			return nil
		})
	if err != nil || n != 2 {
		t.Fatalf("ReapPool = %d, %v", n, err)
	}
	slices.Sort(deleted)
	want := []string{apkpackage.PoolKey(f.registry, "orphan"), apkpackage.PoolKey(f.registry, purged.SHA256)}
	slices.Sort(want)
	if !slices.Equal(deleted, want) {
		t.Errorf("deleted = %v, want %v", deleted, want)
	}
	if n, err := f.store.ReapPool(ctx, f.tenant, f.registry, nil, nil); err != nil || n != 0 {
		t.Errorf("empty ReapPool = %d, %v", n, err)
	}
}

func TestPublishPackageChecked_RefusesAFileACleanupDeleted(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	gone := func(context.Context) (bool, error) { return false, nil }
	if _, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", "1.0-r0", "x86_64"), gone); !errors.Is(err, apkpackage.ErrBlobMissing) {
		t.Fatalf("missing file = %v, want ErrBlobMissing", err)
	}
	if _, err := f.store.GetRepo(ctx, f.tenant, f.registry, edgeMain); !errors.Is(err, apkpackage.ErrNotFound) {
		t.Errorf("a refused publish created the repository: %v", err)
	}
	here := func(context.Context) (bool, error) { return true, nil }
	if _, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, pkg(t, "tool", "1.0-r0", "x86_64"), here); err != nil {
		t.Errorf("stored file = %v", err)
	}
}

func TestPublishPackageChecked_WaitsForACleanupInProgress(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := pkg(t, "tool", "1.0-r0", "x86_64")
	started, release := make(chan struct{}), make(chan struct{})
	var reaped atomic.Bool
	done := make(chan error, 1)
	go func() {
		_, err := f.store.ReapPool(ctx, f.tenant, f.registry, []string{p.SHA256}, func(context.Context, []string) error {
			close(started)
			<-release
			reaped.Store(true)
			return nil
		})
		done <- err
	}()
	<-started

	result := make(chan error, 1)
	go func() {
		_, err := f.store.PublishPackageChecked(ctx, f.tenant, f.registry, []apkpackage.RepoRef{edgeMain}, p, func(context.Context) (bool, error) {
			return !reaped.Load(), nil
		})
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("publish finished during the cleanup: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, apkpackage.ErrBlobMissing) {
		t.Errorf("publish after the cleanup = %v, want ErrBlobMissing", err)
	}
}

func TestListPoolRegistries_ListsHostedApkRegistriesInIDOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var all []apkpackage.PoolRegistry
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
			t.Fatalf("not in id order at %d", i)
		}
	}
	for reg, tenant := range map[string]string{f.registry: f.tenant, f.second: f.tenant, f.other: f.otherTenant} {
		if found[reg] != tenant {
			t.Errorf("registry %s: tenant %q, want %q", reg, found[reg], tenant)
		}
	}
}

func TestDeleteRegistryRows_KeepsTheTombstones(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	publish(t, f, f.registry, pkg(t, "tool", "1.0-r0", "x86_64"), edgeMain)
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", "1.0-r0"), "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil {
		t.Fatal(err)
	}
	if kind, ok := tombstoneKind(t, f, f.registry, "tool"); !ok || kind != tombstones.KindRemoved {
		t.Errorf("tombstone = %q %v, want it kept", kind, ok)
	}
}
