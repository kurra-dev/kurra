package ociregistry

import (
	"context"
	"errors"
	"time"
)

// Scope names the registry every MetaStore call acts on. Stores filter every
// query by both ids.
type Scope struct {
	TenantID   string
	RegistryID string
}

// Sentinel errors a MetaStore returns.
var (
	// ErrNotFound means the blob, manifest, tag or repository asked for is absent.
	ErrNotFound = errors.New("ociregistry: not found")
	// ErrUploadNotFound means the upload session is absent or expired.
	ErrUploadNotFound = errors.New("ociregistry: upload not found")
	// ErrUploadBusy means another request holds the upload's lease.
	ErrUploadBusy = errors.New("ociregistry: upload busy")
	// ErrLeaseLost means the upload changed under a request that held its lease.
	ErrLeaseLost = errors.New("ociregistry: upload lease lost")
	// ErrInvalidPage means a page token is not one the store hands out.
	ErrInvalidPage = errors.New("ociregistry: invalid page token")
)

// MissingRefError is returned by PutManifest when a blob or child manifest the
// manifest refers to is not visible in the repository.
type MissingRefError struct {
	Kind   RefKind
	Digest string
}

func (e *MissingRefError) Error() string {
	return "ociregistry: missing " + string(e.Kind) + " " + e.Digest
}

// Blob is a content-addressed blob. Its bytes live at StorageKey, shared by
// every repository of the registry that links the digest.
type Blob struct {
	Digest     string
	Size       int64
	StorageKey string
}

// BlobRefs counts what still refers to a blob: repositories that link it and
// manifests that name it as a config or layer.
type BlobRefs struct {
	Repos     int
	Manifests int
}

// RefKind is the role a digest plays inside a manifest.
type RefKind string

const (
	RefConfig RefKind = "config"
	RefLayer  RefKind = "layer"
	// RefChild is a manifest listed by an index.
	RefChild RefKind = "child"
)

// Ref is one digest a manifest refers to.
type Ref struct {
	Kind   RefKind
	Digest string
}

// Manifest is a stored manifest's metadata; its bytes live at StorageKey.
type Manifest struct {
	Digest        string
	MediaType     string
	Size          int64
	StorageKey    string
	ArtifactType  string
	SubjectDigest string
	Annotations   map[string]string
	Refs          []Ref // what PutManifest is given; lookups do not return it
	CreatedAt     time.Time
}

// Upload is a resumable blob upload session. The bytes received so far sit in
// Chunks objects; HashState is the marshalled sha256 state over Offset bytes.
type Upload struct {
	ID        string
	Repo      string
	Offset    int64
	Chunks    int
	HashState []byte
	// ChunkKeys are the objects of the committed chunks, in order. It is nil
	// for a session an older version wrote, whose keys derive from its id.
	ChunkKeys []string
	// ObjectKeys are all the objects ReserveObject recorded for the session.
	ObjectKeys []string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	ExpiresAt  time.Time

	// Actor is who started the session (WithActor's identity). Only that
	// actor's context can read or lease it: an upload id names a session but
	// does not entitle its holder to it. Empty for a session started with no
	// actor, which any context without one may continue.
	Actor string

	// LeaseToken is set on the copy LeaseUpload returns and must be passed
	// back to CommitUpload, ReleaseUpload and FinishUpload.
	LeaseToken string
}

// MetaStore is the registry's metadata: repositories, blob links, manifests,
// tags and upload sessions. Implementations scope every call by Scope and
// never touch another registry's rows.
type MetaStore interface {
	// RepoExists reports whether repo has been created by a push.
	RepoExists(ctx context.Context, s Scope, repo string) (bool, error)

	// FindBlob returns the blob if repo links it, ErrNotFound otherwise.
	FindBlob(ctx context.Context, s Scope, repo, digest string) (Blob, error)
	// FindBlobs returns the blobs repo links among digests.
	FindBlobs(ctx context.Context, s Scope, repo string, digests []string) (map[string]Blob, error)
	// RecordBlob links b into repo (creating the repo), registering the blob
	// first if no repository has stored the digest yet. The returned blob is
	// the one the registry now holds: when its StorageKey differs from b's,
	// the digest already existed and the caller deletes its own object.
	RecordBlob(ctx context.Context, s Scope, repo string, b Blob) (Blob, error)
	// MountBlob links an existing blob into repo without copying it. With
	// from set the blob must be linked in that repository, otherwise in any
	// repository of the registry. It reports whether the blob was mounted.
	MountBlob(ctx context.Context, s Scope, repo, digest, from string) (bool, error)
	// BlobRefs counts the references to digest across the registry.
	BlobRefs(ctx context.Context, s Scope, digest string) (BlobRefs, error)

	// CreateUpload starts a session, creating the repo.
	CreateUpload(ctx context.Context, s Scope, u Upload) error
	// GetUpload returns a live session of repo started by ctx's actor (see
	// Upload.Actor); ErrUploadNotFound for anyone else's.
	GetUpload(ctx context.Context, s Scope, repo, id string, now time.Time) (Upload, error)
	// LeaseUpload takes the session's lease for ttl and returns the session
	// with LeaseToken set. A held lease gives ErrUploadBusy together with the
	// session as it stands.
	LeaseUpload(ctx context.Context, s Scope, repo, id string, now time.Time, ttl time.Duration) (Upload, error)
	// CommitUpload stores the session's new progress and drops its lease, if
	// the lease token and the previous offset still match, else ErrLeaseLost.
	CommitUpload(ctx context.Context, s Scope, u Upload, prevOffset int64) error
	// ReserveObject records that the holder of the session's lease is about to
	// write an object under key, else ErrLeaseLost.
	ReserveObject(ctx context.Context, s Scope, id, token, key string) error
	// ReleaseUpload drops a lease without changing the session.
	ReleaseUpload(ctx context.Context, s Scope, id, token string) error
	// FinishUpload records b into repo and deletes the session in one
	// transaction. Semantics of the returned blob are those of RecordBlob.
	FinishUpload(ctx context.Context, s Scope, repo string, b Blob, id, token string) (Blob, error)
	// DeleteUpload removes a session and returns it as it was, or
	// ErrUploadNotFound. A session finished meanwhile is not there, and its
	// objects must then be left alone: one of them may now be a blob.
	DeleteUpload(ctx context.Context, s Scope, id string) (Upload, error)
	// ExpiredUploads lists up to limit sessions whose expiry has passed.
	ExpiredUploads(ctx context.Context, s Scope, now time.Time, limit int) ([]Upload, error)

	// FindManifest returns the manifest of repo with the digest.
	FindManifest(ctx context.Context, s Scope, repo, digest string) (Manifest, error)
	// FindTag returns the manifest of repo the tag points at.
	FindTag(ctx context.Context, s Scope, repo, tag string) (Manifest, error)
	// FindManifests returns which of digests repo holds as manifests.
	FindManifests(ctx context.Context, s Scope, repo string, digests []string) (map[string]bool, error)
	// PutManifest stores m, links it into repo (creating the repo) and, when
	// tag is not empty, points the tag at it. Every config, layer and child in
	// m.Refs must be visible in repo, else a *MissingRefError is returned and
	// nothing is written. Storing a digest the repo already holds is a no-op
	// apart from the tag. A digest removed from repo with a tombstone is
	// refused with a *ManifestRemovedError; one removed by cleanup is brought
	// back. It returns the storage key the registry holds the manifest at:
	// when it differs from m.StorageKey the digest already existed and the
	// caller deletes its own object.
	PutManifest(ctx context.Context, s Scope, repo string, m Manifest, tag string) (string, error)
	// ListTags returns up to limit tags of repo in byte order, after last.
	ListTags(ctx context.Context, s Scope, repo, last string, limit int) ([]string, error)
	// Referrers returns up to limit manifests of repo whose subject is
	// subject, optionally only those of artifactType, oldest first, starting
	// after the page token after ("" for the first). next is the token of the
	// following page, "" when there is none. A token the store did not hand
	// out is ErrInvalidPage.
	Referrers(ctx context.Context, s Scope, repo, subject, artifactType, after string, limit int) (ms []Manifest, next string, err error)

	// DeleteTag removes the tag from repo, leaving the manifest it pointed
	// at. ErrNotFound when the tag is absent.
	DeleteTag(ctx context.Context, s Scope, repo, tag string) error
	// RemoveManifest soft-deletes the manifest in repo together with the tags
	// that point at it: it is no longer served or listed, and the blobs only
	// it names are hidden, but its rows stay until RestoreManifest or
	// PurgeManifest. Unless r.Cleanup, a digest tombstone is written in the
	// same transaction. ErrNotFound when repo holds no such live manifest.
	RemoveManifest(ctx context.Context, s Scope, repo, digest string, r Removal) error
	// RestoreManifest makes a removed manifest live again with the tags the
	// removal took, and clears its removed tombstone. ErrNotFound when there
	// is nothing of that digest, ErrNotRemoved when it is live, ErrPurged
	// when it was purged, ErrRetentionEnded when it was removed at or
	// before cutoff and ErrIncomplete when a blob or child it names is gone.
	RestoreManifest(ctx context.Context, s Scope, repo, digest string, cutoff time.Time) error
	// PurgeManifest deletes a removed manifest's rows for good, turns its
	// tombstone into a permanent purged one and queues the manifest's object,
	// once no other repository holds the digest, for deletion. ErrNotFound
	// when there is no such manifest, ErrNotRemoved when it is live.
	PurgeManifest(ctx context.Context, s Scope, repo, digest string) error
	// ListManifests lists repo's live manifests, or with removed its removed
	// ones.
	ListManifests(ctx context.Context, s Scope, repo string, removed bool) ([]RepoManifest, error)
	// ExpiredRemovals lists up to limit manifests removed at or before cutoff,
	// oldest removal first.
	ExpiredRemovals(ctx context.Context, s Scope, cutoff time.Time, limit int) ([]RepoManifest, error)
	// UntaggedManifests lists up to limit live manifests first pushed before
	// pushedBefore that no tag points at, that no live index names as a child
	// and that are not the artifact of a live subject (a signature or an
	// SBOM), oldest first.
	UntaggedManifests(ctx context.Context, s Scope, pushedBefore time.Time, limit int) ([]RepoManifest, error)
	// UnlinkBlob removes repo's link to the blob unless a manifest linked in
	// repo still names it as its config or a layer, which gives a
	// *BlobReferencedError and changes nothing. ErrNotFound when repo does
	// not link the blob. The check and the removal are atomic with respect
	// to PutManifest.
	UnlinkBlob(ctx context.Context, s Scope, repo, digest string) error
	// TouchBlob restarts the grace period of repo's link to the blob when it
	// was last touched before olderThan. A missing link is not an error.
	TouchBlob(ctx context.Context, s Scope, repo, digest string, olderThan time.Time) error

	// SweepBlobs deletes, in the registry, the blob links no manifest of their
	// repository names and that were last touched before cutoff, and then the
	// blobs no repository links and that were last touched before cutoff. It
	// looks at up to limit of each, rechecks every candidate under a lock a
	// concurrent push takes too, and queues a deleted blob's object for
	// deletion.
	SweepBlobs(ctx context.Context, s Scope, cutoff time.Time, limit int) (SweepResult, error)
	// PendingDeletes lists up to limit object keys waiting for deletion from
	// the bucket, and ForgetDeletes drops keys that were deleted.
	PendingDeletes(ctx context.Context, s Scope, limit int) ([]string, error)
	ForgetDeletes(ctx context.Context, s Scope, keys []string) error
}

// Removal says how a manifest is removed.
type Removal struct {
	// By is the actor and Reason the text recorded on the tombstone.
	By, Reason string
	// Now is the time of the removal.
	Now time.Time
	// Cleanup marks housekeeping of untagged manifests, not a removal of
	// something that must stay gone: no tombstone is written, so the digest
	// can be pushed again.
	Cleanup bool
}

// RepoManifest is a manifest of one repository, as listed for removal and
// cleanup.
type RepoManifest struct {
	Repo   string
	Digest string
	// PushedAt is when the repository first held the digest. RemovedAt is
	// zero for a live manifest.
	PushedAt, RemovedAt time.Time
	// Tombstoned is set when the removal wrote a digest tombstone.
	Tombstoned bool
}

// SweepResult counts what SweepBlobs deleted.
type SweepResult struct {
	Links, Blobs int
}

// Sentinel errors of removal.
var (
	// ErrNotRemoved means the manifest is live, where a removed one is needed.
	ErrNotRemoved = errors.New("ociregistry: manifest is not removed")
	// ErrPurged means the manifest was purged and is gone for good.
	ErrPurged = errors.New("ociregistry: manifest was purged")
	// ErrRetentionEnded means the retention period of a removed manifest has
	// ended, so it can no longer be restored.
	ErrRetentionEnded = errors.New("ociregistry: retention period has ended")
	// ErrIncomplete means a blob or index child the removed manifest names
	// was deleted since, so restoring it would give an image that cannot be
	// pulled.
	ErrIncomplete = errors.New("ociregistry: a blob or manifest the removed manifest names is gone")
)

// ManifestRemovedError is returned by PutManifest for a digest that was
// removed from the repository and has a tombstone: pushing the same digest
// again waits for a restore.
type ManifestRemovedError struct {
	Digest string
}

func (e *ManifestRemovedError) Error() string {
	return "ociregistry: manifest " + e.Digest + " was removed from the repository"
}

// BlobReferencedError is returned by UnlinkBlob while a manifest of the
// repository still names the blob.
type BlobReferencedError struct {
	// Manifest is the digest of one manifest that names the blob.
	Manifest string
}

func (e *BlobReferencedError) Error() string {
	return "ociregistry: blob is referenced by manifest " + e.Manifest
}
