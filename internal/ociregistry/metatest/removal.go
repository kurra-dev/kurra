package metatest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

var longAgo = time.Unix(0, 0).UTC()

// image records a config and a layer in repo and returns their refs.
func image(t *testing.T, e Env, repo string, cfg, layer ociregistry.Blob) []ociregistry.Ref {
	t.Helper()
	for _, b := range []ociregistry.Blob{cfg, layer} {
		_, err := e.Store.RecordBlob(context.Background(), e.A, repo, b)
		must(t, err)
	}
	return []ociregistry.Ref{{Kind: ociregistry.RefConfig, Digest: cfg.Digest}, {Kind: ociregistry.RefLayer, Digest: layer.Digest}}
}

func removal(by string, cleanup bool) ociregistry.Removal {
	return ociregistry.Removal{By: by, Reason: "test", Now: time.Now().UTC(), Cleanup: cleanup}
}

func removeRestorePurge(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, layer := blob(1, 5), blob(2, 10)
	refs := image(t, e, "app", cfg, layer)
	image(t, e, "other", cfg, layer)
	m := manifest(10, refs...)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	must(t, put(ctx, e.Store, e.A, "app", m, "v2"))
	must(t, put(ctx, e.Store, e.A, "other", m, "v1"))

	// Removal takes the manifest, its tags and the layers only it names out of
	// the repository, and leaves the other repository alone.
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("admin", false)))
	if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("removed manifest = %v", err)
	}
	if _, err := e.Store.FindTag(ctx, e.A, "app", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("tag of a removed manifest = %v", err)
	}
	if tags, _ := e.Store.ListTags(ctx, e.A, "app", "", 10); len(tags) != 0 {
		t.Fatalf("tags of a removed manifest = %v", tags)
	}
	if found, _ := e.Store.FindManifests(ctx, e.A, "app", []string{m.Digest}); len(found) != 0 {
		t.Fatalf("FindManifests of a removed manifest = %v", found)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", layer.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("layer of a removed manifest = %v", err)
	}
	if ok, _ := e.Store.MountBlob(ctx, e.A, "third", layer.Digest, "app"); ok {
		t.Fatal("a hidden layer was mounted from its repository")
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "other", m.Digest); err != nil {
		t.Fatalf("manifest of the other repository: %v", err)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "other", layer.Digest); err != nil {
		t.Fatalf("layer of the other repository: %v", err)
	}
	if got, _ := e.Store.ListManifests(ctx, e.A, "app", true); len(got) != 1 || got[0].Digest != m.Digest || !got[0].Tombstoned {
		t.Fatalf("removed manifests = %+v", got)
	}
	if got, _ := e.Store.ListManifests(ctx, e.A, "app", false); len(got) != 0 {
		t.Fatalf("live manifests = %+v", got)
	}

	// The digest stays refused while it is removed, by tag or by digest.
	var removed *ociregistry.ManifestRemovedError
	if err := put(ctx, e.Store, e.A, "app", m, "v3"); !errors.As(err, &removed) || removed.Digest != m.Digest {
		t.Fatalf("push of a removed digest = %v", err)
	}
	if err := put(ctx, e.Store, e.A, "app", m, ""); !errors.As(err, &removed) {
		t.Fatalf("push of a removed digest by digest = %v", err)
	}
	if _, err := e.Store.FindTag(ctx, e.A, "app", "v3"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("refused push left a tag: %v", err)
	}

	// Restore needs a removed manifest inside the retention cutoff.
	if err := e.Store.RestoreManifest(ctx, e.A, "other", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrNotRemoved) {
		t.Fatalf("restore of a live manifest = %v", err)
	}
	if err := e.Store.RestoreManifest(ctx, e.A, "ghost", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("restore in an unknown repository = %v", err)
	}
	if err := e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, time.Now().UTC().Add(time.Hour)); !errors.Is(err, ociregistry.ErrRetentionEnded) {
		t.Fatalf("restore past retention = %v", err)
	}
	must(t, e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, longAgo))
	for _, tag := range []string{"v1", "v2"} {
		if _, err := e.Store.FindTag(ctx, e.A, "app", tag); err != nil {
			t.Fatalf("tag %s after a restore: %v", tag, err)
		}
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", layer.Digest); err != nil {
		t.Fatalf("layer after a restore: %v", err)
	}
	// Restoring cleared the tombstone, so the image can be pushed again.
	must(t, put(ctx, e.Store, e.A, "app", m, "v3"))

	// A purge needs a removed manifest, deletes its rows and keeps the digest refused for good.
	if err := e.Store.PurgeManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotRemoved) {
		t.Fatalf("purge of a live manifest = %v", err)
	}
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("admin", false)))
	must(t, e.Store.PurgeManifest(ctx, e.A, "app", m.Digest))
	if err := e.Store.PurgeManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("second purge = %v", err)
	}
	if keys, _ := e.Store.PendingDeletes(ctx, e.A, 10); len(keys) != 0 {
		t.Fatalf("object queued while another repository holds the digest: %v", keys)
	}
	if err := e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrPurged) {
		t.Fatalf("restore after a purge = %v", err)
	}
	if err := put(ctx, e.Store, e.A, "app", m, "v1"); !errors.As(err, &removed) {
		t.Fatalf("push after a purge = %v", err)
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "other", m.Digest); err != nil {
		t.Fatalf("the other repository lost the manifest: %v", err)
	}

	// The last holder's purge queues the object.
	must(t, e.Store.RemoveManifest(ctx, e.A, "other", m.Digest, removal("admin", false)))
	must(t, e.Store.PurgeManifest(ctx, e.A, "other", m.Digest))
	keys, _ := e.Store.PendingDeletes(ctx, e.A, 10)
	if !slices.Equal(keys, []string{m.StorageKey}) {
		t.Fatalf("queued objects = %v, want the manifest's %s", keys, m.StorageKey)
	}
	must(t, e.Store.ForgetDeletes(ctx, e.A, keys))
	if keys, _ := e.Store.PendingDeletes(ctx, e.A, 10); len(keys) != 0 {
		t.Fatalf("queued objects after forgetting = %v", keys)
	}
}

func removalIsolation(t *testing.T, e Env) {
	ctx := context.Background()
	m := manifest(10)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("admin", false)))

	if err := e.Store.RemoveManifest(ctx, e.B, "app", m.Digest, removal("admin", false)); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("RemoveManifest across registries = %v", err)
	}
	if err := e.Store.RestoreManifest(ctx, e.B, "app", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("RestoreManifest across registries = %v", err)
	}
	if err := e.Store.PurgeManifest(ctx, e.B, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("PurgeManifest across registries = %v", err)
	}
	// A tombstone of one registry does not refuse the digest in another.
	must(t, put(ctx, e.Store, e.B, "app", m, "v1"))
	if got, _ := e.Store.ListManifests(ctx, e.B, "app", true); len(got) != 0 {
		t.Fatalf("removed manifests of another registry = %+v", got)
	}
	if got, _ := e.Store.ExpiredRemovals(ctx, e.B, time.Now().Add(time.Hour), 10); len(got) != 0 {
		t.Fatalf("expired removals of another registry = %+v", got)
	}
}

func cleanupWritesNoTombstone(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, layer := blob(1, 5), blob(2, 10)
	refs := image(t, e, "app", cfg, layer)
	m := manifest(10, refs...)
	must(t, put(ctx, e.Store, e.A, "app", m, ""))

	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("system", true)))
	if got, _ := e.Store.ListManifests(ctx, e.A, "app", true); len(got) != 1 || got[0].Tombstoned {
		t.Fatalf("a cleanup removal = %+v, want one without a tombstone", got)
	}
	// Pushing the digest while it waits for its purge brings it back; its
	// layers have to be pushed again, as they were hidden.
	if err := put(ctx, e.Store, e.A, "app", m, "v1"); err == nil {
		t.Fatal("manifest pushed over hidden layers")
	}
	for _, b := range []ociregistry.Blob{cfg, layer} {
		_, err := e.Store.RecordBlob(ctx, e.A, "app", b)
		must(t, err)
	}
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); err != nil {
		t.Fatalf("manifest after a push over a cleanup removal: %v", err)
	}

	// After its purge the digest can be pushed again: no tombstone was written.
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("system", true)))
	must(t, e.Store.PurgeManifest(ctx, e.A, "app", m.Digest))
	if err := e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("restore of a purged cleanup removal = %v, want not found (it left no tombstone)", err)
	}
	for _, b := range []ociregistry.Blob{cfg, layer} {
		_, err := e.Store.RecordBlob(ctx, e.A, "app", b)
		must(t, err)
	}
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
}

func removalKeepsSharedLayers(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, shared, own := blob(1, 5), blob(2, 10), blob(3, 10)
	for _, b := range []ociregistry.Blob{cfg, shared, own} {
		_, err := e.Store.RecordBlob(ctx, e.A, "app", b)
		must(t, err)
	}
	ref := func(b ociregistry.Blob, kind ociregistry.RefKind) ociregistry.Ref {
		return ociregistry.Ref{Kind: kind, Digest: b.Digest}
	}
	first := manifest(10, ref(cfg, ociregistry.RefConfig), ref(shared, ociregistry.RefLayer), ref(own, ociregistry.RefLayer))
	second := manifest(11, ref(cfg, ociregistry.RefConfig), ref(shared, ociregistry.RefLayer))
	must(t, put(ctx, e.Store, e.A, "app", first, "one"))
	must(t, put(ctx, e.Store, e.A, "app", second, "two"))

	must(t, e.Store.RemoveManifest(ctx, e.A, "app", first.Digest, removal("admin", false)))
	for _, b := range []ociregistry.Blob{cfg, shared} {
		if _, err := e.Store.FindBlob(ctx, e.A, "app", b.Digest); err != nil {
			t.Fatalf("layer %s of a live manifest: %v", b.Digest, err)
		}
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", own.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("layer only the removed manifest names = %v", err)
	}
	// Pushing the layer again brings the link back.
	_, err := e.Store.RecordBlob(ctx, e.A, "app", own)
	must(t, err)
	if _, err := e.Store.FindBlob(ctx, e.A, "app", own.Digest); err != nil {
		t.Fatalf("re-pushed layer: %v", err)
	}
}

func removalAndReferrers(t *testing.T, e Env) {
	ctx := context.Background()
	subject := manifest(10)
	sig := manifest(11)
	sig.SubjectDigest, sig.ArtifactType = subject.Digest, "application/vnd.example.sig"
	must(t, put(ctx, e.Store, e.A, "app", subject, "v1"))
	must(t, put(ctx, e.Store, e.A, "app", sig, ""))
	if got, _ := e.Store.Referrers(ctx, e.A, "app", subject.Digest, ""); len(got) != 1 {
		t.Fatalf("referrers = %v", got)
	}
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", sig.Digest, removal("admin", false)))
	if got, _ := e.Store.Referrers(ctx, e.A, "app", subject.Digest, ""); len(got) != 0 {
		t.Fatalf("a removed referrer is listed: %v", got)
	}
	must(t, e.Store.RestoreManifest(ctx, e.A, "app", sig.Digest, longAgo))
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", subject.Digest, removal("admin", false)))
	if got, _ := e.Store.Referrers(ctx, e.A, "app", subject.Digest, ""); len(got) != 0 {
		t.Fatalf("a removed subject lists referrers: %v", got)
	}
}

func removalTakesReferrers(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, layer := blob(1, 5), blob(2, 10)
	refs := image(t, e, "app", cfg, layer)
	subject := manifest(10, refs...)
	// sig names the subject's layer, so a live sig would keep it readable.
	sig := manifest(11, ociregistry.Ref{Kind: ociregistry.RefLayer, Digest: layer.Digest})
	sig.SubjectDigest = subject.Digest
	nested := manifest(12)
	nested.SubjectDigest = sig.Digest
	gone := manifest(13)
	gone.SubjectDigest = subject.Digest
	must(t, put(ctx, e.Store, e.A, "app", subject, "v1"))
	for _, m := range []ociregistry.Manifest{sig, nested, gone} {
		must(t, put(ctx, e.Store, e.A, "app", m, ""))
	}
	// A referrer removed on its own stays removed when the subject comes back.
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", gone.Digest, removal("admin", false)))

	must(t, e.Store.RemoveManifest(ctx, e.A, "app", subject.Digest, removal("admin", false)))
	for _, m := range []ociregistry.Manifest{subject, sig, nested} {
		if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
			t.Fatalf("manifest %s after the subject's removal = %v", m.Digest, err)
		}
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", layer.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("layer kept readable by a referrer of a removed subject = %v", err)
	}
	if got, _ := e.Store.ListManifests(ctx, e.A, "app", true); len(got) != 4 {
		t.Fatalf("removed manifests = %+v, want the subject and its three referrers", got)
	}

	// Nothing can be attached to a removed subject, or bring a referrer back.
	var removed *ociregistry.ManifestRemovedError
	late := manifest(14)
	late.SubjectDigest = subject.Digest
	if err := put(ctx, e.Store, e.A, "app", late, ""); !errors.As(err, &removed) {
		t.Fatalf("referrer pushed after the subject's removal = %v", err)
	}
	if err := put(ctx, e.Store, e.A, "app", sig, ""); !errors.As(err, &removed) {
		t.Fatalf("push of a removed referrer = %v", err)
	}
	if err := e.Store.RestoreManifest(ctx, e.A, "app", sig.Digest, longAgo); !errors.Is(err, ociregistry.ErrIncomplete) {
		t.Fatalf("restore of a referrer under a removed subject = %v", err)
	}

	must(t, e.Store.RestoreManifest(ctx, e.A, "app", subject.Digest, longAgo))
	for _, m := range []ociregistry.Manifest{subject, sig, nested} {
		if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); err != nil {
			t.Fatalf("manifest %s after the restore: %v", m.Digest, err)
		}
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", layer.Digest); err != nil {
		t.Fatalf("layer after the restore: %v", err)
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "app", gone.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("a referrer removed on its own came back with the subject: %v", err)
	}
	if got, _ := e.Store.Referrers(ctx, e.A, "app", subject.Digest, ""); len(got) != 1 || got[0].Digest != sig.Digest {
		t.Fatalf("referrers after the restore = %+v", got)
	}
	must(t, put(ctx, e.Store, e.A, "app", late, ""))
}

func restoreNeedsItsContent(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, layer := blob(1, 5), blob(2, 10)
	refs := image(t, e, "app", cfg, layer)
	m := manifest(10, refs...)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, removal("admin", false)))

	// A client cleaning up after the manifest deleted a layer.
	must(t, e.Store.UnlinkBlob(ctx, e.A, "app", layer.Digest))
	if err := e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, longAgo); !errors.Is(err, ociregistry.ErrIncomplete) {
		t.Fatalf("restore of an image missing a layer = %v", err)
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("a refused restore made the manifest live: %v", err)
	}
	_, err := e.Store.RecordBlob(ctx, e.A, "app", layer)
	must(t, err)
	must(t, e.Store.RestoreManifest(ctx, e.A, "app", m.Digest, longAgo))
}

func expiredRemovalsAndUntagged(t *testing.T, e Env) {
	ctx := context.Background()
	child, tagged, loose, referrer := manifest(10), manifest(11), manifest(12), manifest(13)
	index := manifest(14, ociregistry.Ref{Kind: ociregistry.RefChild, Digest: child.Digest})
	referrer.SubjectDigest = tagged.Digest
	for _, step := range []struct {
		m   ociregistry.Manifest
		tag string
	}{{child, ""}, {index, "multi"}, {tagged, "v1"}, {loose, ""}, {referrer, ""}} {
		must(t, put(ctx, e.Store, e.A, "app", step.m, step.tag))
	}

	future := time.Now().UTC().Add(time.Hour)
	got, err := e.Store.UntaggedManifests(ctx, e.A, future, 10)
	must(t, err)
	if len(got) != 1 || got[0].Repo != "app" || got[0].Digest != loose.Digest {
		t.Fatalf("untagged manifests = %+v, want only %s (children, tagged images and referrers of live subjects are kept)", got, loose.Digest)
	}
	if got, _ := e.Store.UntaggedManifests(ctx, e.A, longAgo, 10); len(got) != 0 {
		t.Fatalf("untagged manifests pushed before the epoch = %+v", got)
	}

	// The removal of the subject takes its referrer along.
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", tagged.Digest, removal("admin", false)))
	got, err = e.Store.UntaggedManifests(ctx, e.A, future, 10)
	must(t, err)
	if len(got) != 1 || got[0].Digest != loose.Digest {
		t.Fatalf("untagged manifests after the subject was removed = %+v, want only %s", got, loose.Digest)
	}
	// A referrer of a subject the repository never held is an untagged orphan.
	orphan := manifest(15)
	orphan.SubjectDigest = digest(77)
	must(t, put(ctx, e.Store, e.A, "app", orphan, ""))
	got, err = e.Store.UntaggedManifests(ctx, e.A, future, 10)
	must(t, err)
	if len(got) != 2 {
		t.Fatalf("untagged manifests with an orphaned referrer = %+v", got)
	}

	if got, _ := e.Store.ExpiredRemovals(ctx, e.A, longAgo, 10); len(got) != 0 {
		t.Fatalf("expired removals before the removal = %+v", got)
	}
	got, err = e.Store.ExpiredRemovals(ctx, e.A, future, 10)
	must(t, err)
	if len(got) != 2 || got[0].Digest != tagged.Digest || got[1].Digest != referrer.Digest || got[0].RemovedAt.IsZero() {
		t.Fatalf("expired removals = %+v, want the subject and its referrer", got)
	}
}

func sweepBlobs(t *testing.T, e Env) {
	ctx := context.Background()
	cfg, layer, orphan, shared := blob(1, 5), blob(2, 10), blob(3, 7), blob(4, 9)
	refs := image(t, e, "app", cfg, layer)
	for _, repo := range []string{"app", "other"} {
		_, err := e.Store.RecordBlob(ctx, e.A, repo, orphan)
		must(t, err)
	}
	_, err := e.Store.RecordBlob(ctx, e.A, "app", shared)
	must(t, err)
	_, err = e.Store.RecordBlob(ctx, e.A, "other", shared)
	must(t, err)
	m := manifest(10, append(refs, ociregistry.Ref{Kind: ociregistry.RefLayer, Digest: shared.Digest})...)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))

	// Nothing is old enough while the grace period has not passed.
	res, err := e.Store.SweepBlobs(ctx, e.A, longAgo, 100)
	must(t, err)
	if res != (ociregistry.SweepResult{}) {
		t.Fatalf("sweep inside the grace period = %+v", res)
	}

	// Past the grace period the links nothing names go, the referenced ones stay.
	future := time.Now().UTC().Add(time.Hour)
	res, err = e.Store.SweepBlobs(ctx, e.A, future, 100)
	must(t, err)
	if res.Links != 3 || res.Blobs != 1 {
		t.Fatalf("sweep = %+v, want 3 links (the orphan twice, the shared layer of the other repository) and the orphan's blob", res)
	}
	for _, b := range []ociregistry.Blob{cfg, layer, shared} {
		if _, err := e.Store.FindBlob(ctx, e.A, "app", b.Digest); err != nil {
			t.Fatalf("referenced blob %s was swept: %v", b.Digest, err)
		}
	}
	for _, repo := range []string{"app", "other"} {
		if _, err := e.Store.FindBlob(ctx, e.A, repo, orphan.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
			t.Fatalf("orphan link in %s: %v", repo, err)
		}
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "other", shared.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("link nothing names in the other repository: %v", err)
	}
	keys, _ := e.Store.PendingDeletes(ctx, e.A, 10)
	if !slices.Equal(keys, []string{orphan.StorageKey}) {
		t.Fatalf("queued objects = %v, want the orphan's %s", keys, orphan.StorageKey)
	}
	// The blob is gone, so a repository cannot mount it any more.
	if ok, _ := e.Store.MountBlob(ctx, e.A, "third", orphan.Digest, ""); ok {
		t.Fatal("a swept blob was mounted")
	}
	// Another registry is untouched.
	if res, _ := e.Store.SweepBlobs(ctx, e.B, future, 100); res != (ociregistry.SweepResult{}) {
		t.Fatalf("sweep of an empty registry = %+v", res)
	}
}

func sweepIsHeldOffByUse(t *testing.T, e Env) {
	ctx := context.Background()
	idle, touched := blob(1, 5), blob(2, 6)
	for _, b := range []ociregistry.Blob{idle, touched} {
		_, err := e.Store.RecordBlob(ctx, e.A, "app", b)
		must(t, err)
	}
	cutoff := time.Now().UTC().Add(100 * time.Millisecond)
	time.Sleep(200 * time.Millisecond)

	// A read that finds the blob restarts its grace period.
	must(t, e.Store.TouchBlob(ctx, e.A, "app", touched.Digest, time.Now().UTC()))
	// A touch of a blob that was touched recently is not a write.
	must(t, e.Store.TouchBlob(ctx, e.A, "app", idle.Digest, longAgo))
	must(t, e.Store.TouchBlob(ctx, e.A, "ghost", idle.Digest, time.Now().UTC()))

	res, err := e.Store.SweepBlobs(ctx, e.A, cutoff, 100)
	must(t, err)
	if res.Links != 1 {
		t.Fatalf("sweep = %+v, want only the idle blob's link", res)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", touched.Digest); err != nil {
		t.Fatalf("touched blob: %v", err)
	}

	// A mount restarts the grace period of its source and gives a new link.
	other := blob(3, 4)
	_, err = e.Store.RecordBlob(ctx, e.A, "app", other)
	must(t, err)
	cutoff = time.Now().UTC().Add(100 * time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	ok, err := e.Store.MountBlob(ctx, e.A, "second", other.Digest, "app")
	must(t, err)
	if !ok {
		t.Fatal("mount failed")
	}
	res, err = e.Store.SweepBlobs(ctx, e.A, cutoff, 100)
	must(t, err)
	if res.Links != 1 || res.Blobs != 1 {
		t.Fatalf("sweep after a mount = %+v, want only the earlier touched blob's link and row", res)
	}
	for _, repo := range []string{"app", "second"} {
		if _, err := e.Store.FindBlob(ctx, e.A, repo, other.Digest); err != nil {
			t.Fatalf("mounted blob in %s: %v", repo, err)
		}
	}
}
