package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/composerpackage"
)

// uploadOf is a version whose digest, and so reference, is the sha256 of seed.
func uploadOf(t *testing.T, version, seed string) composerpackage.Version {
	t.Helper()
	v := testVersion(t, version)
	sum := sha256.Sum256([]byte(seed))
	v.ContentDigest = hex.EncodeToString(sum[:])
	return v
}

func (e env) publishUpload(t *testing.T, tenantID, registryID, name string, v composerpackage.Version) composerpackage.Version {
	t.Helper()
	vendor, pkg, err := composerpackage.ParseName(name)
	if err != nil {
		t.Fatal(err)
	}
	_, published, err := e.store.PublishVersion(context.Background(), tenantID, registryID, vendor, pkg, v, noop)
	if err != nil {
		t.Fatalf("publish %s %s: %v", name, v.Version, err)
	}
	return published
}

// Each publish raises the package's revision and moves updated_at forward by
// at least a second, so a validator derived from either changes.
func TestStore_RevisionAndUpdatedAtMoveOnEveryChange(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "1.0.0", "a"))
	first, err := e.store.GetPackage(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil {
		t.Fatal(err)
	}
	e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "1.1.0", "b"))
	second, _ := e.store.GetPackage(ctx, tenantID, registryID, "acme", "widgets")
	if second.Revision <= first.Revision {
		t.Fatalf("revision after a second publish = %d, was %d", second.Revision, first.Revision)
	}
	if second.UpdatedAt.Sub(first.UpdatedAt) < time.Second {
		t.Fatalf("updated_at moved %v, want at least a second", second.UpdatedAt.Sub(first.UpdatedAt))
	}

	// A refused publish changes nothing.
	if _, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", uploadOf(t, "1.1.0", "c"), noop); !errors.Is(err, composerpackage.ErrVersionExists) {
		t.Fatalf("duplicate release: err = %v", err)
	}
	if again, _ := e.store.GetPackage(ctx, tenantID, registryID, "acme", "widgets"); again.Revision != second.Revision {
		t.Fatalf("a refused publish bumped the revision to %d", again.Revision)
	}
}

// A dev version moves: the ready upload becomes superseded, keeps its row and
// can still be fetched by its reference, and listings show only the new one.
func TestStore_DevUploadSupersedesAndKeepsTheOldReference(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	old := e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "dev-main", "first"))
	if old.Supersedes != "" {
		t.Fatalf("the first dev upload supersedes %q", old.Supersedes)
	}
	next := e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "dev-main", "second"))
	if next.Supersedes != old.ContentDigest {
		t.Fatalf("supersedes = %q, want the first upload's digest", next.Supersedes)
	}
	third := e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "dev-main", "third"))
	if third.Supersedes != next.ContentDigest {
		t.Fatalf("third upload supersedes %q, want the second's digest", third.Supersedes)
	}

	_, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil || len(versions) != 1 || versions[0].Reference() != third.Reference() {
		t.Fatalf("ListVersions = %v, %v; want only the latest upload", versions, err)
	}

	got, err := e.store.GetVersionByReference(ctx, tenantID, registryID, "acme", "widgets", "dev-main", old.Reference())
	if err != nil || got.State != composerpackage.StateSuperseded || got.RemovedAt == nil {
		t.Fatalf("superseded upload by reference = %+v, %v; want superseded with its supersede time", got, err)
	}
	if time.Since(*got.RemovedAt) > time.Minute {
		t.Fatalf("supersede time = %v, want now", got.RemovedAt)
	}
	got, err = e.store.GetVersionByReference(ctx, tenantID, registryID, "acme", "widgets", "dev-main", third.Reference())
	if err != nil || got.State != composerpackage.StateReady {
		t.Fatalf("latest upload by reference = %+v, %v", got, err)
	}
	// A reference of another version, a wrong spelling or a bad length finds nothing.
	for _, c := range []struct{ version, ref string }{
		{"dev-other", old.Reference()}, {"dev-main", "abc"}, {"dev-main", "0000000000000000000000000000000000000000"},
	} {
		if _, err := e.store.GetVersionByReference(ctx, tenantID, registryID, "acme", "widgets", c.version, c.ref); !errors.Is(err, composerpackage.ErrNotFound) {
			t.Fatalf("GetVersionByReference(%q, %q): err = %v, want ErrNotFound", c.version, c.ref, err)
		}
	}
	// A release is never superseded: it has one upload for good.
	rel := e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "1.0.0", "release"))
	if got, err := e.store.GetVersionByReference(ctx, tenantID, registryID, "acme", "widgets", "1.0.0", rel.Reference()); err != nil || got.State != composerpackage.StateReady {
		t.Fatalf("release by reference = %+v, %v", got, err)
	}
}

// Only one upload of a dev version is pending at a time; a ready one does not
// block a new upload. Concurrent uploads leave one ready upload and the rest
// superseded.
func TestStore_ConcurrentDevUploadsLeaveOneReady(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	// A pending claim blocks a second pending claim of the same dev version.
	release := make(chan struct{})
	started := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", uploadOf(t, "dev-main", "slow"), func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", uploadOf(t, "dev-main", "fast"), noop)
	if !errors.Is(err, composerpackage.ErrVersionPending) {
		t.Fatalf("second dev upload while one is pending: err = %v, want ErrVersionPending", err)
	}
	close(release)
	wg.Wait()

	var ready int
	for i := range 6 {
		seed := string(rune('a' + i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				_, _, err := e.store.PublishVersion(ctx, tenantID, registryID, "acme", "widgets", uploadOf(t, "dev-main", seed), noop)
				if !errors.Is(err, composerpackage.ErrVersionPending) {
					if err != nil {
						t.Errorf("publish: %v", err)
					}
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	if err := e.db.NewRaw("SELECT count(*) FROM composer_package_versions WHERE registry_id = ? AND state = 'ready'", registryID).Scan(ctx, &ready); err != nil {
		t.Fatal(err)
	}
	if ready != 1 {
		t.Fatalf("%d ready uploads of dev-main, want 1", ready)
	}
}

// A package whose versions are all removed keeps its rows: it lists no
// version, stays in the name list, and is still known. A package with only a
// pending upload is unknown.
func TestStore_AllRemovedPackageListsEmptyAndKeepsItsName(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "1.0.0", "a"))
	e.publishUpload(t, tenantID, registryID, "acme/gadgets", uploadOf(t, "1.0.0", "b"))
	if _, err := e.db.ExecContext(ctx, "UPDATE composer_package_versions SET state = 'removed', removed_at = now() WHERE registry_id = ? AND package_id = (SELECT id FROM composer_packages WHERE registry_id = ? AND name = 'widgets')", registryID, registryID); err != nil {
		t.Fatal(err)
	}

	pkg, versions, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "widgets")
	if err != nil || len(versions) != 0 || pkg.Name != "widgets" {
		t.Fatalf("ListVersions of an all-removed package = %v, %v, %v; want an empty list and no error", pkg, versions, err)
	}
	names, modified, err := e.store.ListNames(ctx, tenantID, registryID)
	if err != nil || len(names) != 2 || names[0] != "acme/gadgets" || names[1] != "acme/widgets" || modified.IsZero() {
		t.Fatalf("ListNames = %v, %v, %v; want both names, sorted", names, modified, err)
	}

	// A first upload still in flight does not make the name known.
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = e.store.PublishVersion(ctx, tenantID, registryID, "acme", "pending", uploadOf(t, "1.0.0", "c"), func(context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	if _, _, err := e.store.ListVersions(ctx, tenantID, registryID, "acme", "pending"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("ListVersions of a pending-only package: err = %v, want ErrNotFound", err)
	}
	if names, _, _ := e.store.ListNames(ctx, tenantID, registryID); len(names) != 2 {
		t.Fatalf("ListNames with a pending claim = %v, want the claim left out", names)
	}
	close(release)
	<-done
}

// The name list and lookups by reference are scoped to the registry and the
// tenant.
func TestStore_ListNamesAndReferencesAreScoped(t *testing.T) {
	e := setup(t)
	tenantID, otherTenant := e.tenant(t), e.tenant(t)
	regA, regB := e.hostedRegistry(t, tenantID), e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	up := e.publishUpload(t, tenantID, regA, "acme/widgets", uploadOf(t, "1.0.0", "a"))
	if names, _, err := e.store.ListNames(ctx, tenantID, regB); err != nil || len(names) != 0 {
		t.Fatalf("ListNames of a sibling registry = %v, %v", names, err)
	}
	if names, _, err := e.store.ListNames(ctx, otherTenant, regA); err != nil || len(names) != 0 {
		t.Fatalf("ListNames of another tenant = %v, %v", names, err)
	}
	if _, err := e.store.GetVersionByReference(ctx, tenantID, regB, "acme", "widgets", "1.0.0", up.Reference()); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("reference in a sibling registry: err = %v", err)
	}
	if _, err := e.store.GetVersionByReference(ctx, otherTenant, regA, "acme", "widgets", "1.0.0", up.Reference()); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("reference as another tenant: err = %v", err)
	}
	if _, _, err := e.store.SetAbandoned(ctx, otherTenant, regA, "acme", "widgets", true, ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("SetAbandoned as another tenant: err = %v", err)
	}
}

// The abandoned flag is reversible, names an optional replacement, bumps the
// revision when it changes and does nothing when it does not.
func TestStore_SetAbandoned(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	registryID := e.hostedRegistry(t, tenantID)
	ctx := context.Background()

	if _, _, err := e.store.SetAbandoned(ctx, tenantID, registryID, "acme", "nope", true, ""); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("unknown package: err = %v", err)
	}
	e.publishUpload(t, tenantID, registryID, "acme/widgets", uploadOf(t, "1.0.0", "a"))
	before, _ := e.store.GetPackage(ctx, tenantID, registryID, "acme", "widgets")

	pkg, changed, err := e.store.SetAbandoned(ctx, tenantID, registryID, "acme", "widgets", true, "acme/gadgets")
	if err != nil || !changed || !pkg.Abandoned || pkg.Replacement != "acme/gadgets" || pkg.Revision != before.Revision+1 {
		t.Fatalf("abandon = %+v, changed %v, %v", pkg, changed, err)
	}
	if pkg.UpdatedAt.Sub(before.UpdatedAt) < time.Second {
		t.Fatalf("updated_at moved %v, want at least a second", pkg.UpdatedAt.Sub(before.UpdatedAt))
	}
	again, changed, err := e.store.SetAbandoned(ctx, tenantID, registryID, "acme", "widgets", true, "acme/gadgets")
	if err != nil || changed || again.Revision != pkg.Revision {
		t.Fatalf("repeating the flag = %+v, changed %v, %v; want no change", again, changed, err)
	}
	// Changing only the replacement is a change.
	if got, changed, _ := e.store.SetAbandoned(ctx, tenantID, registryID, "acme", "widgets", true, ""); !changed || got.Replacement != "" || got.Revision != pkg.Revision+1 {
		t.Fatalf("clearing the replacement = %+v, changed %v", got, changed)
	}
	cleared, changed, err := e.store.SetAbandoned(ctx, tenantID, registryID, "acme", "widgets", false, "ignored")
	if err != nil || !changed || cleared.Abandoned || cleared.Replacement != "" {
		t.Fatalf("unabandon = %+v, changed %v, %v", cleared, changed, err)
	}
}
