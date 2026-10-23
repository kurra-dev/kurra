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
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

func hexDigest(c string) string { return strings.Repeat(c, 64) }

// deleteInto records the keys a purge asks to delete.
func deleteInto(deleted *[]string) mavenpackage.BlobDeleter {
	return func(_ context.Context, keys []string) error {
		*deleted = append(*deleted, keys...)
		return nil
	}
}

// release deploys one jar of a release and commits it, so the version is
// ready.
func (f fixture) release(t *testing.T, registryID, version, digest string) {
	t.Helper()
	f.deploy(t, registryID, claimReq(version, "billing-"+version+".jar", digest, p1))
	f.commit(t, registryID, p1, version)
}

// signatureReq claims the detached signature of billing-<version>.jar. A ready
// release takes no new content file, but a signature for a file it holds may
// still arrive, which is how a ready version comes to have a pending claim.
func signatureReq(version, digest string) mavenpackage.ClaimRequest {
	req := claimReq(version, "billing-"+version+".jar.asc", digest, p1)
	req.File.Kind = mavenpackage.KindSignature
	return req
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

func (f fixture) ageRemoval(t *testing.T, registryID string, d time.Duration) {
	t.Helper()
	_, err := f.db.NewRaw(`UPDATE maven_package_versions SET removed_at = removed_at - make_interval(secs => ?)
		WHERE state = 'removed' AND tenant_id = ? AND registry_id = ?`, d.Seconds(), f.tenant, registryID).Exec(context.Background())
	if err != nil {
		t.Fatal(err)
	}
}

func (f fixture) ageClaims(t *testing.T, registryID string, d time.Duration) {
	t.Helper()
	_, err := f.db.NewRaw(`UPDATE maven_package_files SET claimed_at = claimed_at - make_interval(secs => ?)
		WHERE state = 'pending' AND tenant_id = ? AND registry_id = ?`, d.Seconds(), f.tenant, registryID).Exec(context.Background())
	if err != nil {
		t.Fatal(err)
	}
}

// Restore brings a removed release back inside the retention window and
// clears its removal tombstone; it refuses everything else.
func TestStore_RestoreVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))

	past := time.Now().Add(-time.Hour)
	if _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", past); !errors.Is(err, mavenpackage.ErrNotRemoved) {
		t.Fatalf("restoring a ready version: %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "mistake", nil); err != nil {
		t.Fatal(err)
	}
	if f.tombstoneKinds(t, f.a)["1.0.0"] != tombstones.KindRemoved {
		t.Fatalf("tombstones = %v, want a removed tombstone", f.tombstoneKinds(t, f.a))
	}

	// Another tenant's or registry's id finds nothing.
	if _, err := f.store.RestoreVersion(ctx, "00000000-0000-0000-0000-0000000000f1", f.a, group, artifact, "1.0.0", past); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("restore with another tenant's id: %v", err)
	}
	if _, err := f.store.RestoreVersion(ctx, f.tenant, f.b, group, artifact, "1.0.0", past); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("restore in another registry: %v", err)
	}
	if _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, group, artifact, "9.9.9", past); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("restore of an unknown version: %v", err)
	}

	// Past the retention window the version stays removed.
	if _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", time.Now().Add(time.Hour)); !errors.Is(err, mavenpackage.ErrRetentionEnded) {
		t.Fatalf("restore after retention: %v, want ErrRetentionEnded", err)
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a version whose restore was refused is served")
	}

	v, err := f.store.RestoreVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", past)
	if err != nil || v.State != mavenpackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" {
		t.Fatalf("RestoreVersion = %+v, %v", v, err)
	}
	if !f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a restored version is not served")
	}
	if ok, err := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "1.0.0"); err != nil || ok {
		t.Fatalf("the removal tombstone after a restore: %v, %v", ok, err)
	}
	if _, versions, err := f.store.ListVersions(ctx, f.tenant, f.a, group, artifact); err != nil || len(versions) != 1 {
		t.Fatalf("ListVersions after a restore = %+v, %v", versions, err)
	}
	// A removal after a restore tombstones again.
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	if f.tombstoneKinds(t, f.a)["1.0.0"] != tombstones.KindRemoved {
		t.Fatalf("tombstones after a second removal = %v", f.tombstoneKinds(t, f.a))
	}
}

// Purge keeps a permanent purged tombstone, deletes only the objects nothing
// live references, and can be repeated.
func TestStore_PurgeVersion(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	// 2.0.0 shares its jar's bytes with 1.0.0 and 3.0.0 is another registry's.
	f.release(t, f.a, "2.0.0", hexDigest("a"))
	f.release(t, f.b, "1.0.0", hexDigest("c"))

	var deleted []string
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", deleteInto(&deleted)); !errors.Is(err, mavenpackage.ErrNotRemoved) {
		t.Fatalf("purging a ready version: %v, want ErrNotRemoved", err)
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "9.9.9", "admin", deleteInto(&deleted)); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("purging an unknown version: %v, want ErrNotFound", err)
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, group, artifact, "2.0.0", "admin", deleteInto(&deleted)); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("purging in the wrong registry: %v, want ErrNotFound", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("refused purges deleted %v", deleted)
	}

	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, v, "admin", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	// 1.0.0 shares its bytes with the removed 2.0.0, which is not purged yet.
	if v, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", deleteInto(&deleted)); err != nil || v.State != mavenpackage.StatePurged {
		t.Fatalf("PurgeVersion = %+v, %v", v, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("purge deleted %v while a removed version still references the bytes", deleted)
	}
	if kinds := f.tombstoneKinds(t, f.a); kinds["1.0.0"] != tombstones.KindPurged || kinds["2.0.0"] != tombstones.KindRemoved {
		t.Fatalf("tombstones = %v", kinds)
	}
	if _, err := f.store.RestoreVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, mavenpackage.ErrPurged) {
		t.Fatalf("restoring a purged version: %v, want ErrPurged", err)
	}

	// The last reference goes with 2.0.0.
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "2.0.0", "admin", deleteInto(&deleted)); err != nil {
		t.Fatal(err)
	}
	want := mavenpackage.BlobKey(f.a, hexDigest("a"))
	if len(deleted) != 1 || deleted[0] != want {
		t.Fatalf("deleted = %v, want [%s]", deleted, want)
	}
	// The other registry's copy of other bytes is untouched.
	if !f.served(t, f.b, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("another registry's version was affected")
	}

	// A purged version's coordinates are never deployed again.
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("d"), p1)); !errors.Is(err, mavenpackage.ErrVersionRemoved) {
		t.Fatalf("deploying a purged release: %v, want ErrVersionRemoved", err)
	}
	if ok, _ := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "1.0.0"); !ok {
		t.Fatal("the purged tombstone is gone")
	}
}

// A purge whose delete failed leaves the version purged and can be called
// again until the delete goes through.
func TestStore_PurgeVersion_RetryAfterFailedDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("storage down")
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", func(context.Context, []string) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("purge with a failing delete: %v, want the delete error", err)
	}
	if v, err := f.store.GetVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0"); err != nil || v.State != mavenpackage.StatePurged {
		t.Fatalf("version after the failed delete = %+v, %v; want purged", v, err)
	}
	var deleted []string
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", deleteInto(&deleted)); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 {
		t.Fatalf("the retry deleted %v, want the one object", deleted)
	}
}

// A file still being written for a purged version loses its claim, so the
// version never gains a complete file after the purge.
func TestStore_PurgeVersion_DropsPendingClaims(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	late, err := f.store.ClaimFile(ctx, f.tenant, f.a, signatureReq("1.0.0", hexDigest("b")))
	if err != nil {
		t.Fatalf("a signature for a file of a ready release: %v", err)
	}
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	var deleted []string
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", deleteInto(&deleted)); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted = %v, want both objects", deleted)
	}
	if _, err := f.store.CompleteFile(ctx, late, nil); !errors.Is(err, mavenpackage.ErrClaimLost) {
		t.Fatalf("completing a claim of a purged version: %v, want ErrClaimLost", err)
	}
}

// A snapshot, or a release that was never available, is an ordinary delete:
// its rows go, and so do the objects nothing else references.
func TestStore_RemoveVersion_DeletesUnreferencedContent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.deploy(t, f.a, claimReq("3.0-SNAPSHOT", "billing-3.0-SNAPSHOT.jar", hexDigest("a"), p1))
	f.commit(t, f.a, p1, "3.0-SNAPSHOT")
	f.release(t, f.a, "1.0.0", hexDigest("b"))
	// A staged release that shares bytes with the ready one.
	f.deploy(t, f.a, claimReq("2.0.0", "billing-2.0.0.jar", hexDigest("b"), p1))

	var deleted []string
	rm, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "3.0-SNAPSHOT", "admin", "", deleteInto(&deleted))
	if err != nil || !rm.Deleted {
		t.Fatalf("RemoveVersion of a snapshot = %+v, %v", rm, err)
	}
	if want := mavenpackage.BlobKey(f.a, hexDigest("a")); len(deleted) != 1 || deleted[0] != want {
		t.Fatalf("deleted = %v, want [%s]", deleted, want)
	}

	deleted = nil
	rm, err = f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "2.0.0", "admin", "", deleteInto(&deleted))
	if err != nil || !rm.Deleted {
		t.Fatalf("RemoveVersion of a staged release = %+v, %v", rm, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted %v, but the ready release still uses those bytes", deleted)
	}
	if ok, _ := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "2.0.0"); ok {
		t.Fatal("a release that was never available was tombstoned")
	}
}

// A removed release's name stays refused whatever key a caller computes for
// the version, because the tombstone is checked on the version as written.
func TestStore_RemovedReleaseIsRefusedUnderAnyKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}

	for name, mutate := range map[string]func(*mavenpackage.ClaimRequest){
		"as written":      func(*mavenpackage.ClaimRequest) {},
		"another key":     func(r *mavenpackage.ClaimRequest) { r.VersionKey = "something-else" },
		"another builder": func(r *mavenpackage.ClaimRequest) { r.Principal = p2 },
		"a new file":      func(r *mavenpackage.ClaimRequest) { r.File.Path = "com/acme/billing/1.0.0/billing-1.0.0-extra.jar" },
	} {
		req := claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("z"), p1)
		mutate(&req)
		if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, req); !errors.Is(err, mavenpackage.ErrVersionRemoved) {
			t.Errorf("%s: ClaimFile = %v, want ErrVersionRemoved", name, err)
		}
	}
	// The tombstone is the registry's own: another registry deploys the version.
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.b, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("z"), p1)); err != nil {
		t.Errorf("another registry deploying the same version: %v", err)
	}
	if _, _, err := f.store.GetFile(ctx, f.tenant, f.a, group, artifact, "1.0.0", "com/acme/billing/1.0.0/billing-1.0.0-extra.jar"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Errorf("a refused claim left a file row: %v", err)
	}
}

// Every version of a name, in every hosted registry of the tenant, must be
// purged for the ever-hosted record to be released.
func TestStore_AllVersionsPurged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	name := group + ":" + artifact
	if ok, err := f.store.AllVersionsPurged(ctx, f.tenant, name); err != nil || !ok {
		t.Fatalf("no versions: %v, %v; want true", ok, err)
	}
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	f.release(t, f.b, "1.0.0", hexDigest("b"))
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, name); ok {
		t.Fatal("a ready version counts as purged")
	}
	for _, reg := range []string{f.a, f.b} {
		if _, err := f.store.RemoveVersion(ctx, f.tenant, reg, group, artifact, "1.0.0", "admin", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, name); ok {
		t.Fatal("removed versions count as purged")
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if ok, _ := f.store.AllVersionsPurged(ctx, f.tenant, name); ok {
		t.Fatal("true while the other registry still has a removed version")
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.b, group, artifact, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.store.AllVersionsPurged(ctx, f.tenant, name); err != nil || !ok {
		t.Fatalf("every version purged: %v, %v; want true", ok, err)
	}
	// A sibling artifact of the same group is not affected.
	if ok, _ := f.store.AllVersionsPurged(ctx, "00000000-0000-0000-0000-0000000000f1", name); !ok {
		t.Fatal("another tenant's versions leaked into the answer")
	}
}

// A deploy's claim waits for a running content delete, so it never claims
// bytes that are being deleted, and writes its own after the delete.
func TestStore_ClaimWaitsForAContentDelete(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("s"))
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}

	inDelete, release := make(chan struct{}), make(chan struct{})
	purgeDone := make(chan error, 1)
	go func() {
		_, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", func(context.Context, []string) error {
			close(inDelete)
			<-release
			return nil
		})
		purgeDone <- err
	}()
	<-inDelete

	claimDone := make(chan error, 1)
	go func() {
		_, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("2.0.0", "billing-2.0.0.jar", hexDigest("s"), p1))
		claimDone <- err
	}()
	select {
	case err := <-claimDone:
		t.Fatalf("the claim finished while the delete was running: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-purgeDone; err != nil {
		t.Fatalf("purge: %v", err)
	}
	if err := <-claimDone; err != nil {
		t.Fatalf("claim: %v", err)
	}
}

// The reaper lists only pending claims older than the cutoff, deletes the claim
// and the staged rows it alone kept, and never touches a version that is ready,
// removed or purged.
func TestStore_Reaper(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// A stalled first deploy: a pending file that alone keeps a staged
	// version and a package.
	stalled, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("a"), p1))
	if err != nil {
		t.Fatal(err)
	}
	// A ready release with a stalled extra file, a removed and a purged one.
	f.release(t, f.a, "2.0.0", hexDigest("b"))
	extra, err := f.store.ClaimFile(ctx, f.tenant, f.a, signatureReq("2.0.0", hexDigest("c")))
	if err != nil {
		t.Fatal(err)
	}
	f.release(t, f.a, "3.0.0", hexDigest("d"))
	f.release(t, f.a, "4.0.0", hexDigest("e"))
	for _, v := range []string{"3.0.0", "4.0.0"} {
		if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, v, "admin", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "4.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	// Another registry's stalled claim is listed too: the job is global.
	other, err := f.store.ClaimFile(ctx, f.tenant, f.b, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("f"), p1))
	if err != nil {
		t.Fatal(err)
	}
	_ = other

	cutoff := time.Now().Add(-time.Minute)
	if claims, err := f.store.ListStalePending(ctx, cutoff, listAllLimit); err != nil || len(mine(claims, f.tenant)) != 0 {
		t.Fatalf("fresh claims listed as stale: %+v, %v", claims, err)
	}
	f.ageClaims(t, f.a, time.Hour)
	f.ageClaims(t, f.b, time.Hour)

	claims, err := f.store.ListStalePending(ctx, cutoff, listAllLimit)
	if err != nil {
		t.Fatal(err)
	}
	claims = mine(claims, f.tenant)
	if len(claims) != 3 {
		t.Fatalf("stale claims = %+v, want the three pending files", claims)
	}
	for i := 1; i < len(claims); i++ {
		if claims[i].Since.Before(claims[i-1].Since) {
			t.Fatalf("claims are not oldest first: %+v", claims)
		}
	}

	var deleted []string
	for _, c := range claims {
		ok, err := f.store.ReapPending(ctx, c, cutoff, deleteInto(&deleted))
		if err != nil || !ok {
			t.Fatalf("ReapPending(%s) = %v, %v", c.Path, ok, err)
		}
	}
	if len(deleted) != 3 {
		t.Fatalf("deleted = %v, want the three claims' objects", deleted)
	}
	// Reaping again finds nothing.
	if ok, err := f.store.ReapPending(ctx, claims[0], cutoff, nil); err != nil || ok {
		t.Fatalf("second reap = %v, %v; want false", ok, err)
	}
	if _, err := f.store.CompleteFile(ctx, stalled, nil); !errors.Is(err, mavenpackage.ErrClaimLost) {
		t.Fatalf("completing a reaped claim: %v, want ErrClaimLost", err)
	}
	if _, err := f.store.CompleteFile(ctx, extra, nil); !errors.Is(err, mavenpackage.ErrClaimLost) {
		t.Fatalf("completing a reaped extra file: %v, want ErrClaimLost", err)
	}

	// The staged version and package of the stalled first deploy are gone,
	// the ready, removed and purged versions stay as they were.
	if _, err := f.store.GetVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("the staged version of a reaped claim: %v", err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.b, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("the other registry's package of a reaped claim: %v", err)
	}
	// The freed version can be deployed again.
	f.deploy(t, f.a, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("a"), p1))
	for version, state := range map[string]string{"2.0.0": mavenpackage.StateReady, "3.0.0": mavenpackage.StateRemoved, "4.0.0": mavenpackage.StatePurged} {
		v, err := f.store.GetVersion(ctx, f.tenant, f.a, group, artifact, version)
		if err != nil || v.State != state {
			t.Fatalf("version %s = %+v, %v; want %s", version, v, err, state)
		}
	}
	if !f.served(t, f.a, f.tenant, "2.0.0", "billing-2.0.0.jar") {
		t.Fatal("the ready release lost its file")
	}
}

// mine keeps the claims of one tenant: the job lists every tenant's claims
// and the shared dev database may hold others.
func mine(claims []mavenpackage.PendingClaim, tenantID string) []mavenpackage.PendingClaim {
	var out []mavenpackage.PendingClaim
	for _, c := range claims {
		if c.TenantID == tenantID {
			out = append(out, c)
		}
	}
	return out
}

// A claim that finishes between listing and reaping is not reaped, and a
// finishing deploy whose claim was reaped is told so.
func TestStore_ReapPending_RespectsAFinishedDeploy(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	claim, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("a"), p1))
	if err != nil {
		t.Fatal(err)
	}
	f.ageClaims(t, f.a, time.Hour)
	cutoff := time.Now().Add(-time.Minute)
	listed := mine(mustList(t, f, cutoff), f.tenant)
	if len(listed) != 1 {
		t.Fatalf("listed = %+v", listed)
	}
	if _, err := f.store.CompleteFile(ctx, claim, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.store.ReapPending(ctx, listed[0], cutoff, nil); err != nil || ok {
		t.Fatalf("ReapPending of a completed file = %v, %v; want false", ok, err)
	}
	if _, _, err := f.store.GetFile(ctx, f.tenant, f.a, group, artifact, "1.0.0", listed[0].Path); err != nil {
		t.Fatalf("the completed file was reaped: %v", err)
	}
}

func mustList(t *testing.T, f fixture, cutoff time.Time) []mavenpackage.PendingClaim {
	t.Helper()
	claims, err := f.store.ListStalePending(context.Background(), cutoff, listAllLimit)
	if err != nil {
		t.Fatal(err)
	}
	return claims
}

// The listing is global and oldest first, so a shared database holding other
// tenants' stale claims would push this test's claims past a small limit.
const listAllLimit = 1_000_000

// A reap waits for a deploy that is claiming at the same moment and never
// deletes the object that deploy now references.
func TestStore_ReapPending_KeepsContentAClaimNowReferences(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", "billing-1.0.0.jar", hexDigest("a"), p1)); err != nil {
		t.Fatal(err)
	}
	f.ageClaims(t, f.a, time.Hour)
	// A fresh deploy of other bytes under the same digest.
	f.deploy(t, f.a, claimReq("2.0.0", "billing-2.0.0.jar", hexDigest("a"), p1))

	cutoff := time.Now().Add(-time.Minute)
	listed := mine(mustList(t, f, cutoff), f.tenant)
	if len(listed) != 1 {
		t.Fatalf("listed = %+v", listed)
	}
	var deleted []string
	if ok, err := f.store.ReapPending(ctx, listed[0], cutoff, deleteInto(&deleted)); err != nil || !ok {
		t.Fatalf("ReapPending = %v, %v", ok, err)
	}
	if len(deleted) != 0 {
		t.Fatalf("reap deleted %v, which another file references", deleted)
	}
}

// Removing a release while other deploys add files to it ends consistently: the
// version is removed with its tombstone, none of its files is served and no
// error other than the refusals a removed version gives is returned.
func TestStore_ConcurrentRemovalAndDeploy(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))

	var wg sync.WaitGroup
	var bad atomic.Value
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := "billing-1.0.0-" + string(rune('a'+i)) + ".jar"
			claim, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq("1.0.0", name, hexDigest(string(rune('0'+i))), p1))
			switch {
			case err == nil:
				if _, err := f.store.CompleteFile(ctx, claim, nil); err != nil {
					bad.Store(err)
				}
			case errors.Is(err, mavenpackage.ErrVersionRemoved):
			case errors.Is(err, mavenpackage.ErrFileExists): // claimed before the removal: a released version takes no new path
			default:
				bad.Store(err)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
			bad.Store(err)
		}
	}()
	wg.Wait()
	if err, _ := bad.Load().(error); err != nil {
		t.Fatalf("concurrent removal and deploy: %v", err)
	}

	v, err := f.store.GetVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0")
	if err != nil || v.State != mavenpackage.StateRemoved {
		t.Fatalf("version = %+v, %v; want removed", v, err)
	}
	if ok, _ := f.tombs.IsTombstoned(ctx, f.tenant, f.a, ecosystem.Maven, group+":"+artifact, "1.0.0"); !ok {
		t.Fatal("no tombstone after the removal")
	}
	if f.served(t, f.a, f.tenant, "1.0.0", "billing-1.0.0.jar") {
		t.Fatal("a removed version is served")
	}
	if _, versions, err := f.store.ListVersions(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("ListVersions = %+v, %v; want none", versions, err)
	}
}

// A registry purge deletes the rows and keeps every tombstone, so a removed
// name is still refused if the registry's content is re-created.
func TestStore_RegistryPurgeKeepsTombstones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.release(t, f.a, "1.0.0", hexDigest("a"))
	f.release(t, f.a, "2.0.0", hexDigest("b"))
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PurgeVersion(ctx, f.tenant, f.a, group, artifact, "1.0.0", "admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RemoveVersion(ctx, f.tenant, f.a, group, artifact, "2.0.0", "admin", "", nil); err != nil {
		t.Fatal(err)
	}

	hook := mavenpackage.NewPurgeHook(f.store)
	if err := hook.PurgeRegistry(ctx, registries.Registry{ID: f.a, TenantID: f.tenant, Ecosystem: ecosystem.Maven}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetPackage(ctx, f.tenant, f.a, group, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("package after the purge: %v", err)
	}
	kinds := f.tombstoneKinds(t, f.a)
	if kinds["1.0.0"] != tombstones.KindPurged || kinds["2.0.0"] != tombstones.KindRemoved {
		t.Fatalf("tombstones after the registry purge = %v", kinds)
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, err := f.store.ClaimFile(ctx, f.tenant, f.a, claimReq(v, "billing-"+v+".jar", hexDigest("a"), p1)); !errors.Is(err, mavenpackage.ErrVersionRemoved) {
			t.Fatalf("deploying %s after the registry purge: %v, want ErrVersionRemoved", v, err)
		}
	}
}
