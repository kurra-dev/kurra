package ociregistry_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
)

// pushLayers pushes the config and the layer pushImage makes from seed.
func pushLayers(t *testing.T, e *ociregistry.Engine, repo, seed string) (cfg, layer []byte) {
	t.Helper()
	cfg, layer = []byte(`{"seed":"`+seed+`"}`), []byte("layer "+seed)
	for _, d := range [][]byte{cfg, layer} {
		if _, err := e.PutBlob(context.Background(), repo, digestOf(d), bytes.NewReader(d)); err != nil {
			t.Fatal(err)
		}
	}
	return cfg, layer
}

// pushImage pushes an image of one config and one layer, both made from seed,
// and returns its manifest digest. A non-empty tag is pushed with it.
func pushImage(t *testing.T, e *ociregistry.Engine, repo, tag, seed string) string {
	t.Helper()
	ctx := context.Background()
	cfg, layer := pushLayers(t, e, repo, seed)
	body := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, digestOf(cfg), len(cfg), digestOf(layer), len(layer))
	ref := tag
	if ref == "" {
		ref = digestOf([]byte(body))
	}
	if _, err := e.PutManifest(ctx, repo, ref, "", []byte(body)); err != nil {
		t.Fatal(err)
	}
	return digestOf([]byte(body))
}

func TestDeleteByDigestIsRefusedUntilRestored(t *testing.T) {
	f := newFixture()
	e := f.engine(t)
	ctx := ociregistry.WithActor(context.Background(), "token:abc")
	md := pushImage(t, e, "app", "v1", "a")
	body := readManifest(t, e, "app", md)

	if err := e.DeleteManifest(ctx, "app", md); err != nil {
		t.Fatal(err)
	}
	_, err := e.StatManifest(ctx, "app", md)
	wantError(t, err, http.StatusNotFound, "MANIFEST_UNKNOWN")
	_, err = e.StatManifest(ctx, "app", "v1")
	wantError(t, err, http.StatusNotFound, "MANIFEST_UNKNOWN")
	// Pushing the same digest again, by tag or by digest, is refused.
	// The layers are pushed first, as a client does when its blob check says they are missing.
	pushLayers(t, e, "app", "a")
	_, err = e.PutManifest(ctx, "app", "v1", "", body)
	wantError(t, err, http.StatusConflict, "DENIED")
	_, err = e.PutManifest(ctx, "app", md, "", body)
	wantError(t, err, http.StatusConflict, "DENIED")

	if err := e.RestoreManifest(ctx, "app", md, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StatManifest(ctx, "app", "v1"); err != nil {
		t.Fatalf("tag after a restore: %v", err)
	}
	pushImage(t, e, "app", "v2", "a") // the same image pushes again
}

// readManifest returns the bytes of a live manifest, for pushing it again.
func readManifest(t *testing.T, e *ociregistry.Engine, repo, digest string) []byte {
	t.Helper()
	m, err := e.StatManifest(context.Background(), repo, digest)
	if err != nil {
		t.Fatal(err)
	}
	body, err := e.ReadManifest(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestAdminRemoveRestoreAndPurge(t *testing.T) {
	f := newFixture()
	e := f.engine(t)
	ctx := context.Background()
	a := pushImage(t, e, "app", "v1", "a")
	b := pushImage(t, e, "app", "v2", "b")

	// By tag: the manifest goes, with its tag.
	got, err := e.RemoveManifests(ctx, "app", "v1", "user-1", "bad image")
	if err != nil || len(got) != 1 || got[0] != a {
		t.Fatalf("RemoveManifests by tag = %v, %v", got, err)
	}
	if _, err := e.RemoveManifests(ctx, "app", "v1", "user-1", ""); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("removing a removed image's tag = %v", err)
	}
	if _, err := e.RemoveManifests(ctx, "app", "sha256:"+strings.Repeat("0", 64), "user-1", ""); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("removing an unknown digest = %v", err)
	}
	if _, err := e.RemoveManifests(ctx, "Bad Name", "", "user-1", ""); err == nil {
		t.Fatal("removed from an invalid repository name")
	}

	// A purge needs a removed image.
	if _, err := e.PurgeManifests(ctx, "app", b); !errors.Is(err, ociregistry.ErrNotRemoved) {
		t.Fatalf("purge of a live image = %v", err)
	}

	// Without a reference every live manifest goes.
	got, err = e.RemoveManifests(ctx, "app", "", "user-1", "")
	if err != nil || len(got) != 1 || got[0] != b {
		t.Fatalf("RemoveManifests of the repository = %v, %v", got, err)
	}
	if _, err := e.RemoveManifests(ctx, "app", "", "user-1", ""); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("removing from an emptied repository = %v", err)
	}

	// Restore is bounded by the retention period.
	f.now = f.now.Add(31 * 24 * time.Hour)
	if err := e.RestoreManifest(ctx, "app", a, 30); !errors.Is(err, ociregistry.ErrRetentionEnded) {
		t.Fatalf("restore after the retention = %v", err)
	}
	if err := e.RestoreManifest(ctx, "app", a, 60); err != nil {
		t.Fatalf("restore inside a longer retention: %v", err)
	}

	// Purging every removed image of the repository leaves the live one.
	purged, err := e.PurgeManifests(ctx, "app", "")
	if err != nil || len(purged) != 1 || purged[0] != b {
		t.Fatalf("PurgeManifests of the repository = %v, %v", purged, err)
	}
	if _, err := e.PurgeManifests(ctx, "app", ""); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("purging nothing = %v", err)
	}
	if err := e.RestoreManifest(ctx, "app", b, 60); !errors.Is(err, ociregistry.ErrPurged) {
		t.Fatalf("restore after a purge = %v", err)
	}
	if _, err := e.StatManifest(ctx, "app", a); err != nil {
		t.Fatalf("the restored image: %v", err)
	}
}

func TestPurgeDeletesTheManifestObject(t *testing.T) {
	f := newFixture()
	e := f.engine(t)
	ctx := context.Background()
	md := pushImage(t, e, "app", "v1", "a")
	if f.store.Len() != 3 { // config, layer, manifest
		t.Fatalf("%d objects after the push, want 3", f.store.Len())
	}
	if _, err := e.RemoveManifests(ctx, "app", md, "user-1", ""); err != nil {
		t.Fatal(err)
	}
	if f.store.Len() != 3 {
		t.Fatalf("removal deleted objects: %d left, want all 3 kept for a restore", f.store.Len())
	}
	if _, err := e.PurgeManifests(ctx, "app", md); err != nil {
		t.Fatal(err)
	}
	// The manifest is gone; the layers wait for their grace period.
	if f.store.Len() != 2 {
		t.Fatalf("%d objects after the purge, want the 2 blobs", f.store.Len())
	}
}

// failingBlobs fails its first deletes, as a bucket that is briefly down does.
type failingBlobs struct {
	ociregistry.BlobStore
	failures int
}

func (b *failingBlobs) Delete(ctx context.Context, key string) error {
	if b.failures > 0 {
		b.failures--
		return errors.New("bucket unavailable")
	}
	return b.BlobStore.Delete(ctx, key)
}

func TestAFailedObjectDeleteIsRetriedByGarbageCollection(t *testing.T) {
	f := newFixture()
	blobs := &failingBlobs{BlobStore: ociregistry.NewBlobStore(f.store), failures: 1}
	e := f.engine(t, func(c *ociregistry.Config) { c.Blobs = blobs })
	ctx := context.Background()
	md := pushImage(t, e, "app", "v1", "a")
	if _, err := e.RemoveManifests(ctx, "app", md, "user-1", ""); err != nil {
		t.Fatal(err)
	}
	purged, err := e.PurgeManifests(ctx, "app", md)
	if err == nil || len(purged) != 1 {
		t.Fatalf("PurgeManifests = %v, %v; want the purge done and the delete error returned", purged, err)
	}
	if f.store.Len() != 3 {
		t.Fatalf("%d objects, want all 3 while the delete failed", f.store.Len())
	}
	res, err := e.CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30})
	if err != nil || res.Objects != 1 {
		t.Fatalf("CollectGarbage = %+v, %v; want the queued object deleted", res, err)
	}
	if f.store.Len() != 2 {
		t.Fatalf("%d objects after the retry, want 2", f.store.Len())
	}
}

func TestCollectGarbage(t *testing.T) {
	f := newFixture()
	e := f.engine(t)
	ctx := context.Background()
	keep := pushImage(t, e, "app", "v1", "keep")
	loose := pushImage(t, e, "app", "", "loose")
	gone := pushImage(t, e, "app", "", "gone")
	orphan := []byte("orphan layer")
	if _, err := e.PutBlob(ctx, "app", digestOf(orphan), bytes.NewReader(orphan)); err != nil {
		t.Fatal(err)
	}
	u, err := e.StartUpload(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AppendUpload(ctx, "app", u.ID, strings.NewReader("half a layer"), -1); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemoveManifests(ctx, "app", gone, "user-1", ""); err != nil {
		t.Fatal(err)
	}
	const initial = 3*3 + 1 + 1 // three images, the orphan blob and the upload chunk
	if f.store.Len() != initial {
		t.Fatalf("%d objects, want %d", f.store.Len(), initial)
	}

	// Nothing is old enough yet.
	res, err := e.CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30, UntaggedDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Purged)+len(res.Cleaned)+res.Links+res.Blobs+res.Objects+res.Uploads != 0 {
		t.Fatalf("collection of fresh content did something: %+v", res)
	}

	// Past the retention period and the grace period.
	f.now = f.now.Add(31 * 24 * time.Hour)
	res, err = e.CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Purged) != 1 || res.Purged[0].Digest != gone || res.Purged[0].Repo != "app" {
		t.Fatalf("purged = %+v, want the removed image", res.Purged)
	}
	if len(res.Cleaned) != 0 {
		t.Fatalf("untagged cleanup ran without a policy: %+v", res.Cleaned)
	}
	if res.Uploads != 1 {
		t.Fatalf("uploads reaped = %d, want 1", res.Uploads)
	}
	// The removed image's manifest, config and layer, and the orphan. The upload's
	// chunk goes with its session.
	if res.Objects != 4 || res.Blobs != 3 {
		t.Fatalf("collection = %+v, want 4 objects and 3 blobs", res)
	}
	if f.store.Len() != 6 { // the two images that stay, config, layer and manifest each
		t.Fatalf("%d objects left, want 6", f.store.Len())
	}
	for _, ref := range []string{keep, loose} {
		if _, err := e.StatManifest(ctx, "app", ref); err != nil {
			t.Fatalf("image %s after collection: %v", ref, err)
		}
	}
	// Untagged images are only ever collected by policy, and without a tombstone.
	res, err = e.CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30, UntaggedDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Cleaned) != 1 || res.Cleaned[0].Digest != loose || res.Cleaned[0].Tombstoned {
		t.Fatalf("cleaned = %+v, want the untagged image without a tombstone", res.Cleaned)
	}
	if _, err := e.StatManifest(ctx, "app", loose); err == nil {
		t.Fatal("a cleaned image is still served")
	}
	if _, err := e.StatManifest(ctx, "app", keep); err != nil {
		t.Fatalf("the tagged image after cleanup: %v", err)
	}
	// Once its retention has passed, the cleaned image is purged and can be pushed again.
	f.now = f.now.Add(31 * 24 * time.Hour)
	res, err = e.CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30})
	if err != nil || len(res.Purged) != 1 {
		t.Fatalf("second collection = %+v, %v", res, err)
	}
	pushImage(t, e, "app", "", "loose")
	if _, err := e.StatManifest(ctx, "app", loose); err != nil {
		t.Fatalf("the cleaned image pushed again: %v", err)
	}
}

// touchSpy records the thresholds of TouchBlob calls.
type touchSpy struct {
	*memory.Store
	olderThan []time.Time
}

func (s *touchSpy) TouchBlob(ctx context.Context, sc ociregistry.Scope, repo, digest string, olderThan time.Time) error {
	s.olderThan = append(s.olderThan, olderThan)
	return s.Store.TouchBlob(ctx, sc, repo, digest, olderThan)
}

func TestReadingABlobRestartsItsGracePeriod(t *testing.T) {
	f := newFixture()
	spy := &touchSpy{Store: f.meta}
	e := f.engine(t, func(c *ociregistry.Config) { c.Meta = spy; c.GCGrace = 8 * time.Hour })
	ctx := context.Background()
	layer := []byte("layer")
	if _, err := e.PutBlob(ctx, "app", digestOf(layer), bytes.NewReader(layer)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StatBlob(ctx, "app", digestOf(layer)); err != nil {
		t.Fatal(err)
	}
	if len(spy.olderThan) != 1 || !spy.olderThan[0].Equal(f.now.Add(-2*time.Hour)) {
		t.Fatalf("touch thresholds = %v, want one at a quarter of the grace period before now", spy.olderThan)
	}
	// A blob that is not there is not touched.
	if _, err := e.StatBlob(ctx, "app", digestOf([]byte("absent"))); err == nil {
		t.Fatal("absent blob found")
	}
	if len(spy.olderThan) != 1 {
		t.Fatalf("touches = %d, want 1", len(spy.olderThan))
	}
}

func TestManifestObjectsAreNotReusedByAPush(t *testing.T) {
	f := newFixture()
	e := f.engine(t)
	pushImage(t, e, "one", "v1", "a")
	before := f.store.Len()
	pushImage(t, e, "two", "v1", "a") // the same digest in another repository
	// The second push adds its blobs (per repository link, one object per digest)
	// but keeps the first manifest object and discards its own.
	if got := f.store.Len(); got != before {
		t.Fatalf("%d objects after pushing the same image again, want %d (the duplicate manifest object is discarded)", got, before)
	}
}
