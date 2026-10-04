package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
)

// ref is the reference to the package testPackage builds.
func ref(name string, epoch int) rpmpackage.Ref {
	return rpmpackage.Ref{Name: name, Epoch: epoch, Version: "1.0", Release: "1", Arch: "x86_64"}
}

// versioned is a package of the given version with its own file content.
func versioned(t *testing.T, name, version string, epoch int) rpmpackage.Package {
	t.Helper()
	p := testPackage(t, name, epoch)
	key, err := rpmpackage.VersionKey(version, "1", "x86_64")
	if err != nil {
		t.Fatal(err)
	}
	p.Version, p.VersionKey, p.ContentDigest = version, key, "digest-"+name+"-"+version
	return p
}

func (f fixture) publish(t *testing.T, registryID string, p rpmpackage.Package) {
	t.Helper()
	if _, err := f.store.PublishPackage(context.Background(), f.tenant, registryID, p, noStore); err != nil {
		t.Fatalf("publish %s: %v", p.FileName(), err)
	}
}

func (f fixture) tombstone(t *testing.T, registryID, name, version string) (tombstones.Kind, bool) {
	t.Helper()
	page, err := tombstonespg.New(f.database).List(context.Background(), f.tenant, registryID, tombstones.Filter{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Records {
		if key, err := tombstones.CanonicalVersion(registries.RPM, version); err == nil && r.VersionKey == key {
			return r.Kind, true
		}
	}
	return "", false
}

func keysDeleted(into *[]string) func(context.Context, []string) error {
	return func(_ context.Context, keys []string) error {
		*into = append(*into, keys...)
		return nil
	}
}

// A removal turns the package removed at once: it is no longer ready or
// listed, the change counter grows, a removed tombstone stands on the
// canonical key, and the same package cannot be published again under any
// epoch. A second removal and a removal across registry or tenant find
// nothing.
func TestRemovePackage(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 2))
	f.publish(t, f.registry, versioned(t, "tool", "2.0", 0))
	before, _ := f.store.Generation(ctx, f.tenant, f.registry)

	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("remove with the wrong epoch = %v, want ErrNotFound", err)
	}
	for _, c := range []struct{ tenant, registry string }{{f.otherTenant, f.registry}, {f.tenant, f.other}, {f.tenant, f.second}} {
		if _, err := f.store.RemovePackage(ctx, c.tenant, c.registry, ref("tool", 2), "admin", "x"); !errors.Is(err, rpmpackage.ErrNotFound) {
			t.Fatalf("remove through tenant %s registry %s = %v, want ErrNotFound", c.tenant, c.registry, err)
		}
	}

	// "1.00" is another spelling of 1.0.
	spelled := ref("tool", 2)
	spelled.Version = "1.00"
	p, err := f.store.RemovePackage(ctx, f.tenant, f.registry, spelled, "user-1", "bad build")
	if err != nil {
		t.Fatalf("RemovePackage: %v", err)
	}
	if p.State != rpmpackage.StateRemoved || p.RemovedAt == nil || p.RemovedBy != "user-1" || p.Version != "1.0" {
		t.Fatalf("removed = %+v", p)
	}
	if _, err := f.store.GetReady(ctx, f.tenant, f.registry, "tool", "1.0", "1", "x86_64"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("GetReady of a removed package = %v, want ErrNotFound", err)
	}
	ready, _ := f.store.ListReady(ctx, f.tenant, f.registry)
	if len(ready) != 1 || ready[0].Version != "2.0" {
		t.Fatalf("ListReady = %+v, want only 2.0", ready)
	}
	if after, _ := f.store.Generation(ctx, f.tenant, f.registry); after != before+1 {
		t.Fatalf("generation = %d, want %d", after, before+1)
	}
	if kind, ok := f.tombstone(t, f.registry, "tool", "1.0-1/x86_64"); !ok || kind != tombstones.KindRemoved {
		t.Fatalf("tombstone = %q, %v, want removed", kind, ok)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 2), "admin", "x"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("second removal = %v, want ErrNotFound", err)
	}
	for _, epoch := range []int{0, 2, 9} {
		if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", epoch), noStore); !errors.Is(err, rpmpackage.ErrPackageRemoved) {
			t.Fatalf("publish again with epoch %d = %v, want ErrPackageRemoved", epoch, err)
		}
	}
	// The other registry is its own origin.
	f.publish(t, f.second, testPackage(t, "tool", 2))
}

// A removed package comes back inside the retention window with its
// tombstone cleared; past the window, when purged, when not removed or when
// unknown, restore refuses.
func TestRestorePackage(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("tool", 0), time.Now().Add(-time.Hour)); !errors.Is(err, rpmpackage.ErrNotRemoved) {
		t.Fatalf("restore of a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("nope", 0), time.Now().Add(-time.Hour)); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown package = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	gen, _ := f.store.Generation(ctx, f.tenant, f.registry)

	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("tool", 0), time.Now().Add(time.Hour)); !errors.Is(err, rpmpackage.ErrRetentionEnded) {
		t.Fatalf("restore past retention = %v, want ErrRetentionEnded", err)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.second, ref("tool", 0), time.Now().Add(-time.Hour)); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("restore through another registry = %v, want ErrNotFound", err)
	}

	p, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("tool", 0), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RestorePackage: %v", err)
	}
	if p.State != rpmpackage.StateReady || p.RemovedAt != nil || p.RemovedBy != "" {
		t.Fatalf("restored = %+v", p)
	}
	if _, err := f.store.GetReady(ctx, f.tenant, f.registry, "tool", "1.0", "1", "x86_64"); err != nil {
		t.Fatalf("GetReady after a restore: %v", err)
	}
	if after, _ := f.store.Generation(ctx, f.tenant, f.registry); after != gen+1 {
		t.Fatalf("generation = %d, want %d", after, gen+1)
	}
	if _, ok := f.tombstone(t, f.registry, "tool", "1.0-1/x86_64"); ok {
		t.Fatal("the removed tombstone survived a restore")
	}

	// Purged content cannot come back.
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("tool", 0), time.Now().Add(-time.Hour)); !errors.Is(err, rpmpackage.ErrPurged) {
		t.Fatalf("restore of a purged package = %v, want ErrPurged", err)
	}
}

// A purge needs a removed package, upgrades the tombstone to purged for good,
// deletes the file only when no other package row shares it, and can be
// repeated after a failed delete.
func TestPurgePackage(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	shared := testPackage(t, "twin", 0)
	shared.ContentDigest = "digest-tool"
	f.publish(t, f.registry, shared)

	var deleted []string
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", keysDeleted(&deleted)); !errors.Is(err, rpmpackage.ErrNotRemoved) {
		t.Fatalf("purge of a published package = %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("nope", 0), "admin", nil); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("purge of an unknown package = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.second, ref("tool", 0), "admin", keysDeleted(&deleted)); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("purge through another registry = %v, want ErrNotFound", err)
	}

	// The twin still references the same content: nothing is deleted.
	p, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", keysDeleted(&deleted))
	if err != nil || p.State != rpmpackage.StatePurged {
		t.Fatalf("PurgePackage = %+v, %v", p, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("a file another package references was deleted: %v", deleted)
	}
	if kind, ok := f.tombstone(t, f.registry, "tool", "1.0-1/x86_64"); !ok || kind != tombstones.KindPurged {
		t.Fatalf("tombstone = %q, %v, want purged", kind, ok)
	}

	// With the twin removed and purged too, the file goes; a failed delete is
	// retried by purging again.
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("twin", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("storage down")
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("twin", 0), "admin", func(context.Context, []string) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("purge with a failing delete = %v, want the storage error", err)
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("twin", 0), "admin", keysDeleted(&deleted)); err != nil {
		t.Fatalf("repeat purge: %v", err)
	}
	if want := rpmpackage.BlobKey(f.registry, "digest-tool"); len(deleted) != 1 || deleted[0] != want {
		t.Fatalf("deleted = %v, want [%s]", deleted, want)
	}
	if _, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore); !errors.Is(err, rpmpackage.ErrPackageRemoved) {
		t.Fatalf("publish after a purge = %v, want ErrPackageRemoved", err)
	}
}

// A purge deletes under a lock that an upload's claim takes too, so a claim
// that arrives during the delete waits for it and writes its file after.
func TestPurgePackage_ClaimWaitsForTheDelete(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	deleting := make(chan struct{})
	release := make(chan struct{})
	purged := make(chan error, 1)
	go func() {
		_, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", func(context.Context, []string) error {
			close(deleting)
			<-release
			return nil
		})
		purged <- err
	}()
	<-deleting

	claimed := make(chan error, 1)
	go func() {
		_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, versioned(t, "tool", "3.0", 0), noStore)
		claimed <- err
	}()
	select {
	case err := <-claimed:
		t.Fatalf("a claim finished during the delete: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-purged; err != nil {
		t.Fatal(err)
	}
	if err := <-claimed; err != nil {
		t.Fatalf("claim after the delete: %v", err)
	}
}

// The reaper's view: only pending claims older than the cutoff are listed
// and reaped. Ready, removed and purged rows are never touched, a claim whose
// file another row shares keeps the file, and the upload whose claim was
// reaped ends with ErrClaimLost.
func TestReapPending(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "ready", 0))
	f.publish(t, f.registry, testPackage(t, "gone", 0))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("gone", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}

	// Two uploads crash after claiming: one with a file of its own, one
	// whose bytes are the ready package's.
	var wg sync.WaitGroup
	crash := func(p rpmpackage.Package) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }()
			_, _ = f.store.PublishPackage(ctx, f.tenant, f.registry, p, func(context.Context) error { panic("crashed") })
		}()
	}
	own := versioned(t, "dying", "1.0", 0)
	sharing := versioned(t, "sharing", "1.0", 0)
	sharing.ContentDigest = "digest-ready"
	crash(own)
	crash(sharing)
	wg.Wait()

	// The panic left the claims behind (the store's cleanup is not reached).
	// This tenant's claims only: the shared database may hold others.
	mine := func(cutoff time.Time) (out []rpmpackage.PendingClaim) {
		all, err := f.store.ListStalePending(ctx, cutoff, 100000)
		if err != nil {
			t.Fatal(err)
		}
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
	claims := mine(time.Now().Add(time.Hour))
	if len(claims) != 2 {
		t.Fatalf("stale claims = %+v, want the two dead uploads", claims)
	}
	var deleted []string
	for _, c := range claims {
		reaped, err := f.store.ReapPending(ctx, c, time.Now().Add(time.Hour), keysDeleted(&deleted))
		if err != nil || !reaped {
			t.Fatalf("ReapPending %s = %v, %v", c.Name, reaped, err)
		}
		// A second reap finds nothing.
		if again, err := f.store.ReapPending(ctx, c, time.Now().Add(time.Hour), keysDeleted(&deleted)); err != nil || again {
			t.Fatalf("second reap of %s = %v, %v", c.Name, again, err)
		}
	}
	if want := rpmpackage.BlobKey(f.registry, "digest-dying-1.0"); len(deleted) != 1 || deleted[0] != want {
		t.Fatalf("deleted = %v, want only the dead upload's own file %s", deleted, want)
	}
	if got := mine(time.Now().Add(time.Hour)); len(got) != 0 {
		t.Fatalf("claims left after the reap: %+v", got)
	}
	// Ready and removed rows are untouched, and a dead name can be uploaded again.
	if _, err := f.store.GetReady(ctx, f.tenant, f.registry, "ready", "1.0", "1", "x86_64"); err != nil {
		t.Fatalf("ready package after the reap: %v", err)
	}
	if _, err := f.store.RestorePackage(ctx, f.tenant, f.registry, ref("gone", 0), time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("removed package after the reap: %v", err)
	}
	f.publish(t, f.registry, own)
}

// An upload whose claim the reaper deleted finds it gone when it finishes.
func TestReapPending_FinishingUploadSeesLostClaim(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p := versioned(t, "slow", "1.0", 0)
	writing := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, p, func(context.Context) error {
			close(writing)
			<-release
			return nil
		})
		done <- err
	}()
	<-writing
	all, err := f.store.ListStalePending(ctx, time.Now().Add(time.Hour), 100000)
	if err != nil {
		t.Fatal(err)
	}
	reaped := false
	for _, c := range all {
		if c.TenantID == f.tenant && c.Name == "slow" {
			reaped, err = f.store.ReapPending(ctx, c, time.Now().Add(time.Hour), nil)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if !reaped {
		t.Fatal("the claim was not reaped")
	}
	close(release)
	if err := <-done; !errors.Is(err, rpmpackage.ErrClaimLost) {
		t.Fatalf("upload after its claim was reaped = %v, want ErrClaimLost", err)
	}
	if _, err := f.store.GetReady(ctx, f.tenant, f.registry, "slow", "1.0", "1", "x86_64"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("the reaped upload is served: %v", err)
	}
}

// The ever-hosted release question: a name counts as purged only when every
// package of it, in every hosted registry of the tenant, is.
func TestAllVersionsPurged(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	purged := func(tenant, name string) bool {
		ok, err := f.store.AllVersionsPurged(ctx, tenant, name)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !purged(f.tenant, "tool") {
		t.Fatal("a name with no packages is purged")
	}
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	f.publish(t, f.second, testPackage(t, "tool", 0))
	if purged(f.tenant, "tool") {
		t.Fatal("a published package counts as purged")
	}
	if !purged(f.otherTenant, "tool") {
		t.Fatal("another tenant's registry counts")
	}
	for _, registryID := range []string{f.registry, f.second} {
		if _, err := f.store.RemovePackage(ctx, f.tenant, registryID, ref("tool", 0), "admin", "x"); err != nil {
			t.Fatal(err)
		}
	}
	if purged(f.tenant, "tool") {
		t.Fatal("a removed package counts as purged")
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", nil); err != nil {
		t.Fatal(err)
	}
	if purged(f.tenant, "tool") {
		t.Fatal("one registry's purge released the name while the other still holds it")
	}
	if _, err := f.store.PurgePackage(ctx, f.tenant, f.second, ref("tool", 0), "admin", nil); err != nil {
		t.Fatal(err)
	}
	if !purged(f.tenant, "tool") {
		t.Fatal("every package purged, but the name is not released")
	}
}

// Deleting a purged registry's rows keeps its tombstones.
func TestDeleteRegistryRows_KeepsTombstones(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	if _, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DeleteRegistryRows(ctx, f.tenant, f.registry); err != nil {
		t.Fatal(err)
	}
	if kind, ok := f.tombstone(t, f.registry, "tool", "1.0-1/x86_64"); !ok || kind != tombstones.KindRemoved {
		t.Fatalf("tombstone after the rows were deleted = %q, %v", kind, ok)
	}
}

// A removal racing uploads of the same file name leaves one consistent
// outcome: the package ends removed and is never ready again.
func TestRemovePackage_RacingUploads(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.publish(t, f.registry, testPackage(t, "tool", 0))
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := f.store.PublishPackage(ctx, f.tenant, f.registry, testPackage(t, "tool", 0), noStore)
			if !errors.Is(err, rpmpackage.ErrPackageExists) && !errors.Is(err, rpmpackage.ErrPackageRemoved) {
				t.Errorf("racing upload = %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			_, err := f.store.RemovePackage(ctx, f.tenant, f.registry, ref("tool", 0), "admin", "x")
			if err != nil && !errors.Is(err, rpmpackage.ErrNotFound) {
				t.Errorf("racing removal = %v", err)
			}
		}()
	}
	wg.Wait()
	if _, err := f.store.GetReady(ctx, f.tenant, f.registry, "tool", "1.0", "1", "x86_64"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("package ready after a removal raced uploads: %v", err)
	}
}
