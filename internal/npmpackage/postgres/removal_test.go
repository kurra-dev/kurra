package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// keyed is testVersion with the canonical key a real publish computes.
func keyed(t *testing.T, version string) npmpackage.Version {
	t.Helper()
	key, err := tombstones.CanonicalVersion(ecosystem.NPM, version)
	if err != nil {
		t.Fatalf("CanonicalVersion(%q): %v", version, err)
	}
	v := testVersion(version)
	v.VersionKey = key
	return v
}

func publish(t *testing.T, e env, tenantID, registryID, name, version string, tags map[string]string) {
	t.Helper()
	if _, _, err := e.store.PublishVersion(context.Background(), tenantID, registryID, name, keyed(t, version), tags, noop); err != nil {
		t.Fatalf("publish %s@%s: %v", name, version, err)
	}
}

func readyList(t *testing.T, e env, tenantID, registryID, name string) []string {
	t.Helper()
	versions, err := e.store.ListVersions(context.Background(), tenantID, registryID, name)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	out := make([]string, len(versions))
	for i, v := range versions {
		out[i] = v.Version
	}
	return out
}

func tombstoneKind(t *testing.T, e env, tenantID, registryID, name, version string) tombstones.Kind {
	t.Helper()
	page, err := e.tomb.List(context.Background(), tenantID, registryID, tombstones.Filter{Name: name})
	if err != nil {
		t.Fatalf("List tombstones: %v", err)
	}
	key, _ := tombstones.CanonicalVersion(ecosystem.NPM, version)
	for _, ts := range page.Records {
		if ts.VersionKey == key {
			return ts.Kind
		}
	}
	return ""
}

// A removal is soft: the version leaves the ready set at once, its row and a
// removed tombstone stay, the package row keeps the name, and the same
// release can never be published again in any spelling.
func TestStore_RemoveVersion_SoftRemovesAndTombstones(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", map[string]string{"latest": "1.0.0"})
	publish(t, e, tenantID, registryID, "left-pad", "1.1.0", map[string]string{"latest": "1.1.0"})

	pkg, removed, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.1.0", npmpackage.Removal{By: "user-1", Reason: "bad"})
	if err != nil {
		t.Fatalf("RemoveVersion: %v", err)
	}
	if removed.State != npmpackage.StateRemoved || removed.RemovedAt == nil || removed.RemovedBy != "user-1" {
		t.Fatalf("removed row = %+v", removed)
	}
	if pkg.DistTags["latest"] != "1.0.0" {
		t.Fatalf("latest after removing the latest = %q, want 1.0.0", pkg.DistTags["latest"])
	}
	if got := readyList(t, e, tenantID, registryID, "left-pad"); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("ready versions = %v", got)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.1.0"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetVersion of a removed version: err = %v, want ErrNotFound", err)
	}
	if kind := tombstoneKind(t, e, tenantID, registryID, "left-pad", "1.1.0"); kind != tombstones.KindRemoved {
		t.Fatalf("tombstone kind = %q, want removed", kind)
	}
	// Removing it again finds nothing ready.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.1.0", npmpackage.Removal{}); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("second removal: err = %v, want ErrNotFound", err)
	}
}

// Other spellings of a removed release are the same release: the canonical
// key refuses them, so the removal cannot be bypassed.
func TestStore_RemovedVersionCannotBeRepublishedUnderAnotherSpelling(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", nil)
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "v1.0.0", npmpackage.Removal{}); err != nil {
		t.Fatalf("remove by another spelling: %v", err)
	}
	for _, spelling := range []string{"1.0.0", "v1.0.0", "=1.0.0", "1.0.0+build.5"} {
		calls := 0
		_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, spelling), nil,
			func(context.Context) error { calls++; return nil })
		if !errors.Is(err, npmpackage.ErrVersionRemoved) {
			t.Fatalf("republish %q: err = %v, want ErrVersionRemoved", spelling, err)
		}
		if calls != 0 {
			t.Fatalf("republish %q wrote the tarball", spelling)
		}
	}
	// A different release is fine.
	publish(t, e, tenantID, registryID, "left-pad", "1.0.1", nil)
}

// Removing a whole package keeps its row (the name stays owned) and a new
// version can be published at once; a removed one cannot.
func TestStore_RemovePackage_KeepsNameAndAllowsNewVersions(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", map[string]string{"latest": "1.0.0", "beta": "1.0.0"})
	publish(t, e, tenantID, registryID, "left-pad", "1.1.0", map[string]string{"latest": "1.1.0"})

	pkg, removed, err := e.store.RemovePackage(ctx, tenantID, registryID, "left-pad", npmpackage.Removal{By: "admin"})
	if err != nil || len(removed) != 2 {
		t.Fatalf("RemovePackage = %v, %v", removed, err)
	}
	if len(pkg.DistTags) != 0 {
		t.Fatalf("dist-tags after removing the package = %v", pkg.DistTags)
	}
	if got := readyList(t, e, tenantID, registryID, "left-pad"); len(got) != 0 {
		t.Fatalf("ready versions = %v", got)
	}
	names, err := e.store.HostedNames(ctx, tenantID, []string{"left-pad"})
	if err != nil || !names["left-pad"] {
		t.Fatalf("HostedNames = %v, %v; the name must stay owned", names, err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "left-pad", npmpackage.Removal{}); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("second RemovePackage: err = %v, want ErrNotFound", err)
	}

	publish(t, e, tenantID, registryID, "left-pad", "2.0.0", map[string]string{"latest": "2.0.0"})
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.1.0"), nil, noop); !errors.Is(err, npmpackage.ErrVersionRemoved) {
		t.Fatalf("republish of a removed version: err = %v, want ErrVersionRemoved", err)
	}
}

// latest never points at a removed version: it falls back to the highest
// stable version, and a restore moves it back only when the restored version
// is the highest.
func TestStore_LatestIsRecomputed(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0", "2.0.0-beta.1"} {
		publish(t, e, tenantID, registryID, "left-pad", v, nil)
	}
	if _, err := e.store.SetDistTag(ctx, tenantID, registryID, "left-pad", "latest", "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetDistTag(ctx, tenantID, registryID, "left-pad", "next", "2.0.0-beta.1"); err != nil {
		t.Fatal(err)
	}

	pkg, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.2.0", npmpackage.Removal{})
	if err != nil || pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("latest after removing 1.2.0 = %v, %v; want 1.1.0 (never the prerelease)", pkg.DistTags, err)
	}
	pkg, _, err = e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "2.0.0-beta.1", npmpackage.Removal{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pkg.DistTags["next"]; ok {
		t.Fatalf("next still points at a removed version: %v", pkg.DistTags)
	}

	longAgo := time.Now().Add(-time.Hour)
	// Restoring a lower version leaves latest alone.
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{}); err != nil {
		t.Fatal(err)
	}
	pkg, _, err = e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", longAgo)
	if err != nil || pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("latest after restoring 1.0.0 = %v, %v; want 1.1.0", pkg.DistTags, err)
	}
	// Restoring the highest stable version takes latest back.
	pkg, v, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.2.0", longAgo)
	if err != nil || pkg.DistTags["latest"] != "1.2.0" || v.State != npmpackage.StateReady {
		t.Fatalf("restore 1.2.0 = %v, %+v, %v; want latest 1.2.0", pkg.DistTags, v, err)
	}
	// A restored prerelease does not take latest.
	pkg, _, err = e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "2.0.0-beta.1", longAgo)
	if err != nil || pkg.DistTags["latest"] != "1.2.0" {
		t.Fatalf("latest after restoring a prerelease = %v, %v", pkg.DistTags, err)
	}
}

// Restore needs a removed version inside its retention window; it clears the
// removed tombstone, bumps the revision and lets the name be served again.
func TestStore_RestoreVersion(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", map[string]string{"latest": "1.0.0"})
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, npmpackage.ErrNotRemoved) {
		t.Fatalf("restore of a ready version: err = %v, want ErrNotRemoved", err)
	}
	after, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{})
	if err != nil {
		t.Fatal(err)
	}

	// Past its retention: removed at or before the cutoff.
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", time.Now().Add(time.Hour)); !errors.Is(err, npmpackage.ErrRetentionEnded) {
		t.Fatalf("restore past retention: err = %v, want ErrRetentionEnded", err)
	}
	if kind := tombstoneKind(t, e, tenantID, registryID, "left-pad", "1.0.0"); kind != tombstones.KindRemoved {
		t.Fatalf("tombstone after a refused restore = %q, want removed", kind)
	}

	restored, v, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "v1.0.0", time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("restore within retention: %v", err)
	}
	if v.State != npmpackage.StateReady || v.RemovedAt != nil || v.RemovedBy != "" {
		t.Fatalf("restored row = %+v", v)
	}
	if restored.Rev != after.Rev+1 || restored.DistTags["latest"] != "1.0.0" {
		t.Fatalf("package after restore = rev %d (was %d) tags %v", restored.Rev, after.Rev, restored.DistTags)
	}
	if kind := tombstoneKind(t, e, tenantID, registryID, "left-pad", "1.0.0"); kind != "" {
		t.Fatalf("tombstone after restore = %q, want none", kind)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("restored version not served: %v", err)
	}
}

// Purging keeps the row and a permanent purged tombstone; a purged version
// cannot be restored and its tombstone is never cleared.
func TestStore_PurgeVersion(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", nil)
	if _, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "admin"); !errors.Is(err, npmpackage.ErrNotRemoved) {
		t.Fatalf("purge of a ready version: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{}); err != nil {
		t.Fatal(err)
	}
	v, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "admin")
	if err != nil || v.State != npmpackage.StatePurged {
		t.Fatalf("PurgeVersion = %+v, %v", v, err)
	}
	if again, err := e.store.PurgeVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", "admin"); err != nil || again.State != npmpackage.StatePurged {
		t.Fatalf("repeated purge = %+v, %v; want success so a failed blob delete can be retried", again, err)
	}
	if kind := tombstoneKind(t, e, tenantID, registryID, "left-pad", "1.0.0"); kind != tombstones.KindPurged {
		t.Fatalf("tombstone kind = %q, want purged", kind)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", time.Now().Add(-time.Hour)); !errors.Is(err, npmpackage.ErrPurged) {
		t.Fatalf("restore of a purged version: err = %v, want ErrPurged", err)
	}
	cleared, err := e.tomb.ClearRemoved(ctx, tenantID, registryID, ecosystem.NPM, "left-pad", "1.0.0")
	if err != nil || cleared {
		t.Fatalf("ClearRemoved on a purged tombstone = %v, %v; want false", cleared, err)
	}
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.0.0"), nil, noop); !errors.Is(err, npmpackage.ErrVersionRemoved) {
		t.Fatalf("republish of a purged version: err = %v, want ErrVersionRemoved", err)
	}
}

func TestStore_PurgePackage(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", nil)
	publish(t, e, tenantID, registryID, "left-pad", "1.1.0", nil)
	if _, err := e.store.PurgePackage(ctx, tenantID, registryID, "left-pad", "admin"); !errors.Is(err, npmpackage.ErrNotRemoved) {
		t.Fatalf("purge of a package with ready versions: err = %v, want ErrNotRemoved", err)
	}
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "left-pad", npmpackage.Removal{}); err != nil {
		t.Fatal(err)
	}
	purged, err := e.store.PurgePackage(ctx, tenantID, registryID, "left-pad", "admin")
	if err != nil || len(purged) != 2 {
		t.Fatalf("PurgePackage = %v, %v", purged, err)
	}
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if kind := tombstoneKind(t, e, tenantID, registryID, "left-pad", v); kind != tombstones.KindPurged {
			t.Fatalf("tombstone of %s = %q, want purged", v, kind)
		}
	}
}

// Removal, restore and purge are scoped to the tenant: another tenant's
// registry finds nothing and nothing changes.
func TestStore_RemovalIsTenantScoped(t *testing.T) {
	e := setup(t)
	tenantA := e.tenant(t)
	tenantB := e.tenant(t)
	regA := e.hostedRegistry(t, tenantA)
	ctx := context.Background()

	publish(t, e, tenantA, regA, "left-pad", "1.0.0", nil)
	if _, _, err := e.store.RemoveVersion(ctx, tenantB, regA, "left-pad", "1.0.0", npmpackage.Removal{}); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("RemoveVersion as another tenant: err = %v", err)
	}
	if _, _, err := e.store.RestoreVersion(ctx, tenantB, regA, "left-pad", "1.0.0", time.Now()); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("RestoreVersion as another tenant: err = %v", err)
	}
	if _, err := e.store.PurgeVersion(ctx, tenantB, regA, "left-pad", "1.0.0", "x"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("PurgeVersion as another tenant: err = %v", err)
	}
	if got := readyList(t, e, tenantA, regA, "left-pad"); len(got) != 1 {
		t.Fatalf("ready versions after the foreign calls = %v", got)
	}
}

// A publish that fails after its tarball is written (here: the dist-tag
// target is removed meanwhile) leaves a pending claim. The reaper lists only
// stale pending rows, deletes the blob while the claim is locked, and leaves
// ready rows and fresh claims alone.
func TestStore_ReapPending(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", map[string]string{"latest": "1.0.0"})
	publish(t, e, tenantID, registryID, "left-pad", "1.1.0", map[string]string{"latest": "1.1.0"})

	// 1.2.0 tags "beta" at 1.1.0, which is removed after the claim and the
	// blob write, so the publish fails and the claim stays.
	blobWrites := 0
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.2.0"), map[string]string{"beta": "1.1.0"}, func(ctx context.Context) error {
		blobWrites++
		_, _, err := e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.1.0", npmpackage.Removal{})
		return err
	})
	if !errors.Is(err, npmpackage.ErrInvalidDistTag) || blobWrites != 1 {
		t.Fatalf("publish with a vanishing tag target: err = %v, writes = %d", err, blobWrites)
	}
	if got := readyList(t, e, tenantID, registryID, "left-pad"); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("ready versions = %v", got)
	}
	// While the claim is held the version cannot be published again.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.2.0"), nil, noop); !errors.Is(err, npmpackage.ErrVersionExists) {
		t.Fatalf("publish over a pending claim: err = %v, want ErrVersionExists", err)
	}

	mine := func(cutoff time.Time) []npmpackage.PendingClaim {
		t.Helper()
		all, err := e.store.ListStalePending(ctx, cutoff, 1000)
		if err != nil {
			t.Fatalf("ListStalePending: %v", err)
		}
		var out []npmpackage.PendingClaim
		for _, c := range all {
			if c.TenantID == tenantID {
				out = append(out, c)
			}
		}
		return out
	}

	// A fresh claim is not stale.
	if got := mine(time.Now().Add(-time.Minute)); len(got) != 0 {
		t.Fatalf("fresh claim listed as stale: %+v", got)
	}
	stale := mine(time.Now().Add(time.Minute))
	if len(stale) != 1 || stale[0].Name != "left-pad" || stale[0].Version != "1.2.0" || stale[0].RegistryID != registryID {
		t.Fatalf("stale claims = %+v; want only left-pad@1.2.0 (never a ready or removed row)", stale)
	}

	// A claim reaped against a cutoff it does not meet is left alone and its
	// blob is not deleted.
	deleted := 0
	reaped, err := e.store.ReapPending(ctx, stale[0], time.Now().Add(-time.Minute), func(context.Context) error { deleted++; return nil })
	if err != nil || reaped || deleted != 0 {
		t.Fatalf("ReapPending of a fresh claim = %v, %v, deleted %d", reaped, err, deleted)
	}
	// A failing blob delete keeps the claim.
	errBlob := errors.New("blob store down")
	if _, err := e.store.ReapPending(ctx, stale[0], time.Now().Add(time.Minute), func(context.Context) error { return errBlob }); !errors.Is(err, errBlob) {
		t.Fatalf("ReapPending with a failing delete: err = %v", err)
	}
	if got := mine(time.Now().Add(time.Minute)); len(got) != 1 {
		t.Fatalf("claim lost to a failed blob delete: %+v", got)
	}

	reaped, err = e.store.ReapPending(ctx, stale[0], time.Now().Add(time.Minute), func(context.Context) error { deleted++; return nil })
	if err != nil || !reaped || deleted != 1 {
		t.Fatalf("ReapPending = %v, %v, deleted %d", reaped, err, deleted)
	}
	if got := mine(time.Now().Add(time.Minute)); len(got) != 0 {
		t.Fatalf("claim still listed after the reap: %+v", got)
	}
	// Reaped again: nothing to do, no delete.
	reaped, err = e.store.ReapPending(ctx, stale[0], time.Now().Add(time.Minute), func(context.Context) error { deleted++; return nil })
	if err != nil || reaped || deleted != 1 {
		t.Fatalf("second ReapPending = %v, %v, deleted %d", reaped, err, deleted)
	}

	// The ready version is untouched and the version can be published now.
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("ready version lost: %v", err)
	}
	publish(t, e, tenantID, registryID, "left-pad", "1.2.0", nil)
}

// A failed publish drops the package row it created (so a failed first
// publish does not leave the name owned) but never one that still has
// removed versions.
func TestStore_AbandonedClaimDropsOnlyAnEmptyPackage(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.0.0"), map[string]string{"beta": "9.9.9"}, noop)
	if !errors.Is(err, npmpackage.ErrInvalidDistTag) {
		t.Fatalf("err = %v", err)
	}
	// Claims that fail before the tarball leave nothing at all.
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("package after a refused claim: err = %v", err)
	}

	// A claim whose last step fails: the tag target is gone by then.
	publish(t, e, tenantID, registryID, "other", "1.0.0", nil)
	if _, _, err := e.store.RemovePackage(ctx, tenantID, registryID, "other", npmpackage.Removal{}); err != nil {
		t.Fatal(err)
	}
	// "other" keeps its row (removed versions exist), so reaping a claim on
	// it must not drop it.
	_, _, err = e.store.PublishVersion(ctx, tenantID, registryID, "other", keyed(t, "2.0.0"), map[string]string{"latest": "2.0.0"}, func(ctx context.Context) error { return errors.New("write failed") })
	if err == nil {
		t.Fatal("publish with a failing store succeeded")
	}
	if _, err := e.store.GetPackage(ctx, tenantID, registryID, "other"); err != nil {
		t.Fatalf("package with removed versions dropped by an abandoned claim: %v", err)
	}
}

// Unpublish and publish racing on one package never leave a ready version
// without a row or tags pointing at removed versions.
func TestStore_ConcurrentRemoveAndPublish(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, registryID, "left-pad", "1.0.0", map[string]string{"latest": "1.0.0"})

	var wg sync.WaitGroup
	start := make(chan struct{})
	var removeErr, publishErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, _, removeErr = e.store.RemoveVersion(ctx, tenantID, registryID, "left-pad", "1.0.0", npmpackage.Removal{})
	}()
	go func() {
		defer wg.Done()
		<-start
		_, _, publishErr = e.store.PublishVersion(ctx, tenantID, registryID, "left-pad", keyed(t, "1.1.0"), map[string]string{"latest": "1.1.0"}, noop)
	}()
	close(start)
	wg.Wait()
	if removeErr != nil || publishErr != nil {
		t.Fatalf("remove = %v, publish = %v", removeErr, publishErr)
	}
	pkg, err := e.store.GetPackage(ctx, tenantID, registryID, "left-pad")
	if err != nil {
		t.Fatal(err)
	}
	got := readyList(t, e, tenantID, registryID, "left-pad")
	if len(got) != 1 || got[0] != "1.1.0" || pkg.DistTags["latest"] != "1.1.0" {
		t.Fatalf("ready = %v, tags = %v; want only 1.1.0 as latest", got, pkg.DistTags)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, registryID, "left-pad", "1.0.0"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("removed version served: err = %v", err)
	}
}

// Purging a registry through the registries purger deletes its tarballs and,
// through the npm hook, its package and version rows, and nothing of the
// tenant's other registry.
func TestStore_RegistryPurgeDeletesNpmRows(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	regA := e.hostedRegistry(t, tenantID)
	regB := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, regA, "left-pad", "1.0.0", nil)
	publish(t, e, tenantID, regB, "left-pad", "1.0.0", nil)
	blobs := memstore.New()
	keyA, keyB := npmpackage.TarballKey(regA, "left-pad", "1.0.0"), npmpackage.TarballKey(regB, "left-pad", "1.0.0")
	for _, k := range []string{keyA, keyB} {
		if _, err := blobs.Put(ctx, k, strings.NewReader("bytes")); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := e.regs.Remove(ctx, tenantID, regA); err != nil {
		t.Fatalf("Remove registry: %v", err)
	}
	current, err := e.regs.GetAny(ctx, tenantID, regA)
	if err != nil {
		t.Fatal(err)
	}
	purger := registries.Purger{
		Store:   e.regs,
		Content: func(context.Context, string) (storage.Store, error) { return blobs, nil },
		Hooks:   []registries.PurgeHook{npmpackage.NewPurgeHook(e.store)},
	}
	if _, deleted, err := purger.Purge(ctx, current); err != nil || deleted != 1 {
		t.Fatalf("Purge: deleted = %d, err = %v", deleted, err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regA, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("package of the purged registry: err = %v, want ErrNotFound", err)
	}
	if ok, _ := blobs.Exists(ctx, keyA); ok {
		t.Fatal("the purged registry's tarball survived")
	}
	if _, err := e.store.GetVersion(ctx, tenantID, regB, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("other registry's version: %v", err)
	}
	if ok, _ := blobs.Exists(ctx, keyB); !ok {
		t.Fatal("the other registry's tarball was deleted")
	}
}

// DeleteRegistryRows removes one registry's packages and versions only.
func TestStore_DeleteRegistryRows(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	regA := e.hostedRegistry(t, tenantID)
	regB := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	publish(t, e, tenantID, regA, "left-pad", "1.0.0", nil)
	publish(t, e, tenantID, regA, "right-pad", "1.0.0", nil)
	publish(t, e, tenantID, regB, "left-pad", "1.0.0", nil)

	n, err := e.store.DeleteRegistryRows(ctx, tenantID, regA)
	if err != nil || n != 2 {
		t.Fatalf("DeleteRegistryRows = %d, %v; want 2", n, err)
	}
	if _, err := e.store.GetPackage(ctx, tenantID, regA, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("package of the purged registry: err = %v", err)
	}
	if _, err := e.store.GetVersion(ctx, tenantID, regB, "left-pad", "1.0.0"); err != nil {
		t.Fatalf("other registry's version: %v", err)
	}
	if n, err := e.store.DeleteRegistryRows(ctx, tenantID, regA); err != nil || n != 0 {
		t.Fatalf("repeated DeleteRegistryRows = %d, %v", n, err)
	}
}
