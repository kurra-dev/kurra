// Package metatest is the behaviour suite every ociregistry.MetaStore must
// pass, run by the in-memory and the PostgreSQL store.
package metatest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// Env is a store with two registries: A and B belong to the same tenant or to
// different ones, and must never see each other's data.
type Env struct {
	Store ociregistry.MetaStore
	A, B  ociregistry.Scope
}

func digest(n int) string { return fmt.Sprintf("sha256:%064x", n) }

func blob(n int, size int64) ociregistry.Blob {
	return ociregistry.Blob{Digest: digest(n), Size: size, StorageKey: "blobs/" + uuid.NewString()}
}

func manifest(n int, refs ...ociregistry.Ref) ociregistry.Manifest {
	return ociregistry.Manifest{
		Digest: digest(n), MediaType: ociregistry.MediaTypeOCIManifest, Size: 100,
		StorageKey: "manifests/" + uuid.NewString(), Refs: refs,
	}
}

// Run runs the suite; newEnv returns a fresh environment per subtest.
func Run(t *testing.T, newEnv func(t *testing.T) Env) {
	tests := map[string]func(t *testing.T, e Env){
		"blob links are per repository":           blobLinks,
		"same digest keeps the first object":      blobDedupe,
		"mount needs a visible link":              mount,
		"blob reference counts":                   blobRefs,
		"upload lease commit and finish":          uploadLifecycle,
		"upload lease is exclusive":               uploadLease,
		"upload expiry":                           uploadExpiry,
		"upload belongs to its actor":             uploadActor,
		"manifest put is atomic":                  manifestAtomic,
		"manifest put links tags and children":    manifestTags,
		"tag listing pages in byte order":         tagPaging,
		"referrers filter by subject and type":    referrers,
		"referrers page in push order":            referrersPaged,
		"deleting tags, manifests and blob links": deletions,
		"registries are isolated from each other": isolation,
		"remove, restore and purge manifests":     removeRestorePurge,
		"removal is per registry":                 removalIsolation,
		"cleanup writes no tombstone":             cleanupWritesNoTombstone,
		"removal keeps layers a live image names": removalKeepsSharedLayers,
		"removal and referrers":                   removalAndReferrers,
		"removal takes referrers with it":         removalTakesReferrers,
		"restore needs the image's content":       restoreNeedsItsContent,
		"expired removals and untagged manifests": expiredRemovalsAndUntagged,
		"sweeping blob links and blobs":           sweepBlobs,
		"use holds a sweep off":                   sweepIsHeldOffByUse,
	}
	for name, fn := range tests {
		t.Run(name, func(t *testing.T) { fn(t, newEnv(t)) })
	}
}

func put(ctx context.Context, s ociregistry.MetaStore, sc ociregistry.Scope, repo string, m ociregistry.Manifest, tag string) error {
	_, err := s.PutManifest(ctx, sc, repo, m, tag)
	return err
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func blobLinks(t *testing.T, e Env) {
	ctx := context.Background()
	b := blob(1, 10)
	got, err := e.Store.RecordBlob(ctx, e.A, "app/one", b)
	must(t, err)
	if got != b {
		t.Fatalf("stored %v, want %v", got, b)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app/one", b.Digest); err != nil {
		t.Fatalf("linked repo: %v", err)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app/two", b.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("unlinked repo: %v, want ErrNotFound", err)
	}
	found, err := e.Store.FindBlobs(ctx, e.A, "app/one", []string{b.Digest, digest(2)})
	must(t, err)
	if len(found) != 1 || found[b.Digest] != b {
		t.Fatalf("FindBlobs = %v", found)
	}
	if ok, _ := e.Store.RepoExists(ctx, e.A, "app/one"); !ok {
		t.Fatal("push did not create the repo")
	}
	if ok, _ := e.Store.RepoExists(ctx, e.A, "app/two"); ok {
		t.Fatal("repo exists without a push")
	}
}

func blobDedupe(t *testing.T, e Env) {
	ctx := context.Background()
	first := blob(1, 10)
	_, err := e.Store.RecordBlob(ctx, e.A, "a", first)
	must(t, err)
	second := blob(1, 10)
	got, err := e.Store.RecordBlob(ctx, e.A, "b", second)
	must(t, err)
	if got.StorageKey != first.StorageKey {
		t.Fatalf("second push kept key %q, want the first object %q", got.StorageKey, first.StorageKey)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "b", first.Digest); err != nil {
		t.Fatalf("second repo has no link: %v", err)
	}
}

func mount(t *testing.T, e Env) {
	ctx := context.Background()
	b := blob(1, 10)
	_, err := e.Store.RecordBlob(ctx, e.A, "src", b)
	must(t, err)

	ok, err := e.Store.MountBlob(ctx, e.A, "dst", b.Digest, "src")
	must(t, err)
	if !ok {
		t.Fatal("mount from the linking repo refused")
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "dst", b.Digest); err != nil {
		t.Fatalf("mounted blob not visible: %v", err)
	}
	if ok, _ := e.Store.MountBlob(ctx, e.A, "dst2", b.Digest, "elsewhere"); ok {
		t.Fatal("mount from a repo that does not link the blob succeeded")
	}
	if ok, _ := e.Store.MountBlob(ctx, e.A, "dst2", digest(9), ""); ok {
		t.Fatal("mount of an unknown blob succeeded")
	}
	if ok, _ := e.Store.MountBlob(ctx, e.A, "dst3", b.Digest, ""); !ok {
		t.Fatal("mount without from found no repo linking the blob")
	}
	if ok, _ := e.Store.RepoExists(ctx, e.A, "dst2"); ok {
		t.Fatal("a refused mount created the repo")
	}
}

func blobRefs(t *testing.T, e Env) {
	ctx := context.Background()
	layer, cfg := blob(1, 10), blob(2, 5)
	for _, b := range []ociregistry.Blob{layer, cfg} {
		_, err := e.Store.RecordBlob(ctx, e.A, "a", b)
		must(t, err)
	}
	_, err := e.Store.RecordBlob(ctx, e.A, "b", layer)
	must(t, err)
	must(t, put(ctx, e.Store, e.A, "a", manifest(10,
		ociregistry.Ref{Kind: ociregistry.RefConfig, Digest: cfg.Digest},
		ociregistry.Ref{Kind: ociregistry.RefLayer, Digest: layer.Digest}), "v1"))
	refs, err := e.Store.BlobRefs(ctx, e.A, layer.Digest)
	must(t, err)
	if refs != (ociregistry.BlobRefs{Repos: 2, Manifests: 1}) {
		t.Fatalf("layer refs = %+v, want 2 repos and 1 manifest", refs)
	}
	refs, err = e.Store.BlobRefs(ctx, e.A, digest(99))
	must(t, err)
	if refs != (ociregistry.BlobRefs{}) {
		t.Fatalf("unknown blob refs = %+v", refs)
	}
}

// newUpload starts a session in repo "app" of registry A.
func newUpload(t *testing.T, e Env, now time.Time) ociregistry.Upload {
	t.Helper()
	u := ociregistry.Upload{ID: uuid.NewString(), Repo: "app", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)}
	must(t, e.Store.CreateUpload(context.Background(), e.A, u))
	return u
}

func uploadLifecycle(t *testing.T, e Env) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	u := newUpload(t, e, now)

	got, err := e.Store.GetUpload(ctx, e.A, "app", u.ID, now)
	must(t, err)
	if got.Offset != 0 || got.Chunks != 0 || got.Repo != "app" {
		t.Fatalf("new upload = %+v", got)
	}
	leased, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now, time.Minute)
	must(t, err)
	if leased.LeaseToken == "" {
		t.Fatal("lease returned no token")
	}
	must(t, e.Store.ReserveObject(ctx, e.A, u.ID, leased.LeaseToken, "k1"))
	must(t, e.Store.ReserveObject(ctx, e.A, u.ID, leased.LeaseToken, "k2"))
	next := leased
	next.Offset, next.Chunks, next.HashState, next.ChunkKeys = 42, 1, []byte{1, 2, 3}, []string{"k2"}
	next.UpdatedAt, next.ExpiresAt = now.Add(time.Second), now.Add(2*time.Hour)
	must(t, e.Store.CommitUpload(ctx, e.A, next, 0))
	after, err := e.Store.GetUpload(ctx, e.A, "app", u.ID, now)
	must(t, err)
	if after.Offset != 42 || after.Chunks != 1 || string(after.HashState) != "\x01\x02\x03" || after.LeaseToken != "" {
		t.Fatalf("committed upload = %+v", after)
	}
	if !slices.Equal(after.ChunkKeys, []string{"k2"}) || !slices.Equal(after.ObjectKeys, []string{"k1", "k2"}) {
		t.Fatalf("committed upload's keys = %q and %q", after.ChunkKeys, after.ObjectKeys)
	}
	if err := e.Store.ReserveObject(ctx, e.A, u.ID, next.LeaseToken, "k3"); !errors.Is(err, ociregistry.ErrLeaseLost) {
		t.Fatalf("stale reserve = %v, want ErrLeaseLost", err)
	}
	// The lease was dropped by the commit; a stale commit is refused.
	if err := e.Store.CommitUpload(ctx, e.A, next, 0); !errors.Is(err, ociregistry.ErrLeaseLost) {
		t.Fatalf("stale commit = %v, want ErrLeaseLost", err)
	}

	leased, err = e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now, time.Minute)
	must(t, err)
	b := blob(7, 42)
	stored, err := e.Store.FinishUpload(ctx, e.A, "app", b, u.ID, leased.LeaseToken)
	must(t, err)
	if stored != b {
		t.Fatalf("finished blob = %v", stored)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", b.Digest); err != nil {
		t.Fatalf("finished blob not linked: %v", err)
	}
	if _, err := e.Store.GetUpload(ctx, e.A, "app", u.ID, now); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("finished upload still there: %v", err)
	}
	if _, err := e.Store.FinishUpload(ctx, e.A, "app", b, u.ID, leased.LeaseToken); !errors.Is(err, ociregistry.ErrLeaseLost) {
		t.Fatalf("second finish = %v, want ErrLeaseLost", err)
	}
}

func uploadLease(t *testing.T, e Env) {
	ctx := context.Background()
	now := time.Now().UTC()
	u := newUpload(t, e, now)
	first, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now, time.Minute)
	must(t, err)
	busy, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now.Add(time.Second), time.Minute)
	if !errors.Is(err, ociregistry.ErrUploadBusy) {
		t.Fatalf("second lease = %v, want ErrUploadBusy", err)
	}
	if busy.ID != u.ID || busy.LeaseToken != "" {
		t.Fatalf("busy session = %+v, want the session without a token", busy)
	}
	// An expired lease can be taken over, and the old holder then loses.
	second, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now.Add(2*time.Minute), time.Minute)
	must(t, err)
	stale := first
	stale.Offset = 5
	if err := e.Store.CommitUpload(ctx, e.A, stale, 0); !errors.Is(err, ociregistry.ErrLeaseLost) {
		t.Fatalf("commit by the old holder = %v, want ErrLeaseLost", err)
	}
	must(t, e.Store.ReleaseUpload(ctx, e.A, u.ID, second.LeaseToken))
	if _, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now.Add(2*time.Minute), time.Minute); err != nil {
		t.Fatalf("lease after release: %v", err)
	}
	if _, err := e.Store.LeaseUpload(ctx, e.A, "other", u.ID, now, time.Minute); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("lease through another repo = %v, want ErrUploadNotFound", err)
	}
	if _, err := e.Store.LeaseUpload(ctx, e.A, "app", "not-a-uuid", now, time.Minute); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("lease of a malformed id = %v, want ErrUploadNotFound", err)
	}
}

func uploadExpiry(t *testing.T, e Env) {
	ctx := context.Background()
	now := time.Now().UTC()
	u := newUpload(t, e, now)
	if _, err := e.Store.GetUpload(ctx, e.A, "app", u.ID, now.Add(2*time.Hour)); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("expired get = %v, want ErrUploadNotFound", err)
	}
	if _, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now.Add(2*time.Hour), time.Minute); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("expired lease = %v, want ErrUploadNotFound", err)
	}
	none, err := e.Store.ExpiredUploads(ctx, e.A, now, 10)
	must(t, err)
	if len(none) != 0 {
		t.Fatalf("live upload listed as expired: %v", none)
	}
	list, err := e.Store.ExpiredUploads(ctx, e.A, now.Add(2*time.Hour), 10)
	must(t, err)
	if len(list) != 1 || list[0].ID != u.ID || list[0].Repo != "app" {
		t.Fatalf("expired = %+v", list)
	}
	leased, err := e.Store.LeaseUpload(ctx, e.A, "app", u.ID, now, time.Minute)
	must(t, err)
	must(t, e.Store.ReserveObject(ctx, e.A, u.ID, leased.LeaseToken, "k1"))
	if _, err := e.Store.DeleteUpload(ctx, e.B, u.ID); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("DeleteUpload from another registry = %v, want ErrUploadNotFound", err)
	}
	deleted, err := e.Store.DeleteUpload(ctx, e.A, u.ID)
	must(t, err)
	if deleted.ID != u.ID || deleted.ChunkKeys != nil || !slices.Equal(deleted.ObjectKeys, []string{"k1"}) {
		t.Fatalf("deleted upload = %+v, want it as it was", deleted)
	}
	list, _ = e.Store.ExpiredUploads(ctx, e.A, now.Add(2*time.Hour), 10)
	if len(list) != 0 {
		t.Fatalf("deleted upload still listed: %v", list)
	}
	// Deleting it again, or one that finished meanwhile, deletes nothing: the
	// caller then leaves the session's chunks alone.
	if _, err := e.Store.DeleteUpload(ctx, e.A, u.ID); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("second DeleteUpload = %v, want ErrUploadNotFound", err)
	}
}

// An upload session is for the actor that started it: another actor that
// learns the id can neither see nor lease it, and a session with no recorded
// actor stays open to a context with none.
func uploadActor(t *testing.T, e Env) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	alice := ociregistry.WithActor(context.Background(), "alice")
	bob := ociregistry.WithActor(context.Background(), "bob")

	owned := ociregistry.Upload{ID: uuid.NewString(), Repo: "app", Actor: "alice", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour)}
	must(t, e.Store.CreateUpload(alice, e.A, owned))

	got, err := e.Store.GetUpload(alice, e.A, "app", owned.ID, now)
	must(t, err)
	if got.Actor != "alice" {
		t.Fatalf("session actor = %q, want alice", got.Actor)
	}
	for name, ctx := range map[string]context.Context{"another actor": bob, "no actor": context.Background()} {
		if _, err := e.Store.GetUpload(ctx, e.A, "app", owned.ID, now); !errors.Is(err, ociregistry.ErrUploadNotFound) {
			t.Errorf("GetUpload by %s = %v, want ErrUploadNotFound", name, err)
		}
		if _, err := e.Store.LeaseUpload(ctx, e.A, "app", owned.ID, now, time.Minute); !errors.Is(err, ociregistry.ErrUploadNotFound) {
			t.Errorf("LeaseUpload by %s = %v, want ErrUploadNotFound", name, err)
		}
	}
	// The refused attempts took no lease: the owner is not locked out.
	if _, err := e.Store.LeaseUpload(alice, e.A, "app", owned.ID, now, time.Minute); err != nil {
		t.Fatalf("the owner's lease after another actor's attempts: %v", err)
	}

	open := newUpload(t, e, now) // no actor recorded
	if _, err := e.Store.LeaseUpload(context.Background(), e.A, "app", open.ID, now, time.Minute); err != nil {
		t.Fatalf("a session with no actor, leased by a context with none: %v", err)
	}
}

func manifestAtomic(t *testing.T, e Env) {
	ctx := context.Background()
	have := blob(1, 10)
	_, err := e.Store.RecordBlob(ctx, e.A, "other", have)
	must(t, err)

	m := manifest(10, ociregistry.Ref{Kind: ociregistry.RefLayer, Digest: have.Digest})
	err = put(ctx, e.Store, e.A, "app", m, "v1")
	var missing *ociregistry.MissingRefError
	if !errors.As(err, &missing) || missing.Digest != have.Digest {
		t.Fatalf("PutManifest = %v, want a MissingRefError for %s", err, have.Digest)
	}
	if ok, _ := e.Store.RepoExists(ctx, e.A, "app"); ok {
		t.Fatal("a refused push created the repo")
	}
	if _, err := e.Store.FindTag(ctx, e.A, "app", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("tag after a refused push: %v", err)
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("manifest after a refused push: %v", err)
	}

	child := manifest(11)
	index := manifest(12, ociregistry.Ref{Kind: ociregistry.RefChild, Digest: child.Digest})
	err = put(ctx, e.Store, e.A, "app", index, "")
	if !errors.As(err, &missing) || missing.Kind != ociregistry.RefChild {
		t.Fatalf("index without its child = %v, want a MissingRefError", err)
	}
}

func manifestTags(t *testing.T, e Env) {
	ctx := context.Background()
	m1, m2 := manifest(1), manifest(2)
	must(t, put(ctx, e.Store, e.A, "app", m1, "latest"))
	got, err := e.Store.FindTag(ctx, e.A, "app", "latest")
	must(t, err)
	if got.Digest != m1.Digest || got.MediaType != m1.MediaType || got.Size != 100 || got.StorageKey != m1.StorageKey {
		t.Fatalf("tag -> %+v", got)
	}
	byDigest, err := e.Store.FindManifest(ctx, e.A, "app", m1.Digest)
	must(t, err)
	if byDigest.Digest != m1.Digest {
		t.Fatalf("by digest -> %+v", byDigest)
	}

	// Pushing the same digest again is a no-op; a new tag repoints.
	must(t, put(ctx, e.Store, e.A, "app", m1, ""))
	must(t, put(ctx, e.Store, e.A, "app", m2, "latest"))
	got, _ = e.Store.FindTag(ctx, e.A, "app", "latest")
	if got.Digest != m2.Digest {
		t.Fatalf("repointed tag -> %s", got.Digest)
	}

	// The same manifest in a second repo is a separate link.
	if _, err := e.Store.FindManifest(ctx, e.A, "app2", m1.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("manifest in an unrelated repo: %v", err)
	}
	index := manifest(3, ociregistry.Ref{Kind: ociregistry.RefChild, Digest: m1.Digest})
	must(t, put(ctx, e.Store, e.A, "app", index, "multi"))
	present, err := e.Store.FindManifests(ctx, e.A, "app", []string{m1.Digest, digest(50)})
	must(t, err)
	if !present[m1.Digest] || present[digest(50)] {
		t.Fatalf("FindManifests = %v", present)
	}
}

func tagPaging(t *testing.T, e Env) {
	ctx := context.Background()
	m := manifest(1)
	tags := []string{"b", "A", "a", "10", "2", "v1.0", "_x"}
	for _, tag := range tags {
		must(t, put(ctx, e.Store, e.A, "app", m, tag))
	}
	all, err := e.Store.ListTags(ctx, e.A, "app", "", 100)
	must(t, err)
	want := []string{"10", "2", "A", "_x", "a", "b", "v1.0"} // byte order
	if fmt.Sprint(all) != fmt.Sprint(want) {
		t.Fatalf("tags = %v, want %v", all, want)
	}
	page, _ := e.Store.ListTags(ctx, e.A, "app", "2", 3)
	if fmt.Sprint(page) != fmt.Sprint([]string{"A", "_x", "a"}) {
		t.Fatalf("page after 2 = %v", page)
	}
	none, _ := e.Store.ListTags(ctx, e.A, "app", "v1.0", 3)
	if len(none) != 0 {
		t.Fatalf("page past the end = %v", none)
	}
	none, _ = e.Store.ListTags(ctx, e.A, "ghost", "", 3)
	if len(none) != 0 {
		t.Fatalf("tags of an unknown repo = %v", none)
	}
}

func referrers(t *testing.T, e Env) {
	ctx := context.Background()
	subject := manifest(1)
	must(t, put(ctx, e.Store, e.A, "app", subject, ""))
	sig := manifest(2)
	sig.SubjectDigest, sig.ArtifactType = subject.Digest, "application/vnd.example.sig"
	sig.Annotations = map[string]string{"k": "v"}
	sbom := manifest(3)
	sbom.SubjectDigest, sbom.ArtifactType = subject.Digest, "application/vnd.example.sbom"
	other := manifest(4)
	other.SubjectDigest = digest(77)
	for _, m := range []ociregistry.Manifest{sig, sbom, other} {
		must(t, put(ctx, e.Store, e.A, "app", m, ""))
	}
	elsewhere := manifest(5)
	elsewhere.SubjectDigest = subject.Digest
	must(t, put(ctx, e.Store, e.A, "other", elsewhere, ""))

	all, err := appReferrers(ctx, e, subject.Digest, "")
	must(t, err)
	if len(all) != 2 || all[0].Digest != sig.Digest || all[1].Digest != sbom.Digest {
		t.Fatalf("referrers = %+v, want sig then sbom in push order", all)
	}
	if all[0].ArtifactType != sig.ArtifactType || all[0].Annotations["k"] != "v" || all[0].MediaType != sig.MediaType {
		t.Fatalf("referrer descriptor fields lost: %+v", all[0])
	}
	filtered, _ := appReferrers(ctx, e, subject.Digest, "application/vnd.example.sbom")
	if len(filtered) != 1 || filtered[0].Digest != sbom.Digest {
		t.Fatalf("filtered = %+v", filtered)
	}
	none, _ := appReferrers(ctx, e, digest(404), "")
	if len(none) != 0 {
		t.Fatalf("referrers of an unknown subject = %v", none)
	}
}

// appReferrers is the first page of the referrers of subject in A's "app",
// large enough for any test.
func appReferrers(ctx context.Context, e Env, subject, artifactType string) ([]ociregistry.Manifest, error) {
	ms, _, err := e.Store.Referrers(ctx, e.A, "app", subject, artifactType, "", 1000)
	return ms, err
}

// referrersPaged walks the referrers of a subject page by page: every
// referrer once, in push order, with the filter applied on every page, and
// no token after the last page.
func referrersPaged(t *testing.T, e Env) {
	ctx := context.Background()
	subject := manifest(1)
	must(t, put(ctx, e.Store, e.A, "app", subject, ""))
	var want, wantSBOM []string
	for i := range 7 {
		m := manifest(10 + i)
		m.SubjectDigest, m.ArtifactType = subject.Digest, "application/vnd.example.sig"
		if i%2 == 0 {
			m.ArtifactType = "application/vnd.example.sbom"
			wantSBOM = append(wantSBOM, m.Digest)
		}
		must(t, put(ctx, e.Store, e.A, "app", m, ""))
		want = append(want, m.Digest)
	}
	walk := func(artifactType string, limit int) (got []string, pages int) {
		after := ""
		for {
			ms, next, err := e.Store.Referrers(ctx, e.A, "app", subject.Digest, artifactType, after, limit)
			must(t, err)
			if len(ms) > limit {
				t.Fatalf("a page of %d referrers, limit %d", len(ms), limit)
			}
			for _, m := range ms {
				got = append(got, m.Digest)
			}
			pages++
			if next == "" {
				return got, pages
			}
			if len(ms) == 0 || pages > 10 {
				t.Fatalf("page %d has %d referrers and a next token %q", pages, len(ms), next)
			}
			after = next
		}
	}
	if got, pages := walk("", 3); !slices.Equal(got, want) || pages != 3 {
		t.Fatalf("paged referrers = %v in %d pages, want %v in 3", got, pages, want)
	}
	if got, pages := walk("", 7); !slices.Equal(got, want) || pages != 1 {
		t.Fatalf("a page as large as the list = %v in %d pages, want one page", got, pages)
	}
	if got, pages := walk("application/vnd.example.sbom", 2); !slices.Equal(got, wantSBOM) || pages != 2 {
		t.Fatalf("filtered pages = %v in %d pages, want %v in 2", got, pages, wantSBOM)
	}
	if _, _, err := e.Store.Referrers(ctx, e.A, "app", subject.Digest, "", "not-a-token", 3); !errors.Is(err, ociregistry.ErrInvalidPage) {
		t.Fatalf("a malformed page token: err = %v, want ErrInvalidPage", err)
	}
}

func deletions(t *testing.T, e Env) {
	ctx := context.Background()
	layer, cfg := blob(1, 10), blob(2, 5)
	for _, repo := range []string{"app", "other"} {
		for _, b := range []ociregistry.Blob{layer, cfg} {
			_, err := e.Store.RecordBlob(ctx, e.A, repo, b)
			must(t, err)
		}
	}
	refs := []ociregistry.Ref{{Kind: ociregistry.RefConfig, Digest: cfg.Digest}, {Kind: ociregistry.RefLayer, Digest: layer.Digest}}
	m := manifest(10, refs...)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	must(t, put(ctx, e.Store, e.A, "app", m, "v2"))
	must(t, put(ctx, e.Store, e.A, "other", m, "v1"))

	// A blob a linked manifest names stays linked; the refusal names the manifest.
	var held *ociregistry.BlobReferencedError
	if err := e.Store.UnlinkBlob(ctx, e.A, "app", layer.Digest); !errors.As(err, &held) || held.Manifest != m.Digest {
		t.Fatalf("UnlinkBlob of a referenced blob = %v, want a BlobReferencedError for %s", err, m.Digest)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "app", layer.Digest); err != nil {
		t.Fatalf("a refused unlink removed the link: %v", err)
	}

	// Deleting a tag keeps the manifest and the other tag.
	must(t, e.Store.DeleteTag(ctx, e.A, "app", "v1"))
	if err := e.Store.DeleteTag(ctx, e.A, "app", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("DeleteTag of a deleted tag = %v", err)
	}
	if _, err := e.Store.FindTag(ctx, e.A, "app", "v2"); err != nil {
		t.Fatalf("the other tag: %v", err)
	}
	if _, err := e.Store.FindManifest(ctx, e.A, "app", m.Digest); err != nil {
		t.Fatalf("manifest after deleting a tag: %v", err)
	}

	// Removing a manifest removes its tags in that repository only.
	rm := ociregistry.Removal{By: "tester", Reason: "test", Now: time.Now().UTC()}
	must(t, e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, rm))
	if err := e.Store.RemoveManifest(ctx, e.A, "app", m.Digest, rm); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("RemoveManifest twice = %v", err)
	}
	if err := e.Store.RemoveManifest(ctx, e.A, "ghost", m.Digest, rm); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("RemoveManifest in an unknown repo = %v", err)
	}
	if _, err := e.Store.FindTag(ctx, e.A, "app", "v2"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("tag of a deleted manifest: %v", err)
	}
	if _, err := e.Store.FindTag(ctx, e.A, "other", "v1"); err != nil {
		t.Fatalf("a tag of another repository: %v", err)
	}
	// The other repository's manifest still protects its blobs; this one's no longer does.
	if err := e.Store.UnlinkBlob(ctx, e.A, "other", layer.Digest); !errors.As(err, &held) {
		t.Fatalf("UnlinkBlob in the repo that kept the manifest = %v", err)
	}
	must(t, e.Store.UnlinkBlob(ctx, e.A, "app", layer.Digest))
	if err := e.Store.UnlinkBlob(ctx, e.A, "app", layer.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("UnlinkBlob twice = %v", err)
	}
	if _, err := e.Store.FindBlob(ctx, e.A, "other", layer.Digest); err != nil {
		t.Fatalf("another repository's link: %v", err)
	}
	// A manifest cannot be pushed over a missing blob.
	if err := put(ctx, e.Store, e.A, "app", manifest(11, refs...), "v3"); err == nil {
		t.Fatal("manifest pushed over an unlinked blob")
	}

	// Another registry cannot delete anything here.
	if err := e.Store.RemoveManifest(ctx, e.B, "other", m.Digest, rm); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("RemoveManifest across registries = %v", err)
	}
	if err := e.Store.UnlinkBlob(ctx, e.B, "other", cfg.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("UnlinkBlob across registries = %v", err)
	}
	if err := e.Store.DeleteTag(ctx, e.B, "other", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("DeleteTag across registries = %v", err)
	}
}

func isolation(t *testing.T, e Env) {
	ctx := context.Background()
	b := blob(1, 10)
	_, err := e.Store.RecordBlob(ctx, e.A, "app", b)
	must(t, err)
	m := manifest(2)
	must(t, put(ctx, e.Store, e.A, "app", m, "v1"))
	u := newUpload(t, e, time.Now().UTC())

	if _, err := e.Store.FindBlob(ctx, e.B, "app", b.Digest); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("blob visible in another registry: %v", err)
	}
	if ok, _ := e.Store.MountBlob(ctx, e.B, "app", b.Digest, ""); ok {
		t.Fatal("blob mounted across registries")
	}
	if _, err := e.Store.FindTag(ctx, e.B, "app", "v1"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("tag visible in another registry: %v", err)
	}
	if ok, _ := e.Store.RepoExists(ctx, e.B, "app"); ok {
		t.Fatal("repo visible in another registry")
	}
	if _, err := e.Store.GetUpload(ctx, e.B, "app", u.ID, time.Now()); !errors.Is(err, ociregistry.ErrUploadNotFound) {
		t.Fatalf("upload visible in another registry: %v", err)
	}
	if refs, _ := e.Store.BlobRefs(ctx, e.B, b.Digest); refs != (ociregistry.BlobRefs{}) {
		t.Fatalf("refs counted across registries: %+v", refs)
	}
	// Same names in the other registry are independent.
	other, err := e.Store.RecordBlob(ctx, e.B, "app", blob(1, 10))
	must(t, err)
	if other.StorageKey == b.StorageKey {
		t.Fatal("registries share a blob object")
	}
}
