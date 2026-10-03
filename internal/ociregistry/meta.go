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
	CreatedAt time.Time
	UpdatedAt time.Time
	ExpiresAt time.Time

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
	// GetUpload returns a live session of repo.
	GetUpload(ctx context.Context, s Scope, repo, id string, now time.Time) (Upload, error)
	// LeaseUpload takes the session's lease for ttl and returns the session
	// with LeaseToken set. A held lease gives ErrUploadBusy together with the
	// session as it stands.
	LeaseUpload(ctx context.Context, s Scope, repo, id string, now time.Time, ttl time.Duration) (Upload, error)
	// CommitUpload stores the session's new progress and drops its lease, if
	// the lease token and the previous offset still match, else ErrLeaseLost.
	CommitUpload(ctx context.Context, s Scope, u Upload, prevOffset int64) error
	// ReleaseUpload drops a lease without changing the session.
	ReleaseUpload(ctx context.Context, s Scope, id, token string) error
	// FinishUpload records b into repo and deletes the session in one
	// transaction. Semantics of the returned blob are those of RecordBlob.
	FinishUpload(ctx context.Context, s Scope, repo string, b Blob, id, token string) (Blob, error)
	// DeleteUpload removes a session.
	DeleteUpload(ctx context.Context, s Scope, id string) error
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
	// apart from the tag.
	PutManifest(ctx context.Context, s Scope, repo string, m Manifest, tag string) error
	// ListTags returns up to limit tags of repo in byte order, after last.
	ListTags(ctx context.Context, s Scope, repo, last string, limit int) ([]string, error)
	// Referrers returns the manifests of repo whose subject is subject,
	// optionally only those of artifactType, oldest first.
	Referrers(ctx context.Context, s Scope, repo, subject, artifactType string) ([]Manifest, error)

	// DeleteTag removes the tag from repo, leaving the manifest it pointed
	// at. ErrNotFound when the tag is absent.
	DeleteTag(ctx context.Context, s Scope, repo, tag string) error
	// DeleteManifest unlinks the manifest from repo together with every tag
	// of repo that points at it. ErrNotFound when repo does not hold it.
	DeleteManifest(ctx context.Context, s Scope, repo, digest string) error
	// UnlinkBlob removes repo's link to the blob unless a manifest linked in
	// repo still names it as its config or a layer, which gives a
	// *BlobReferencedError and changes nothing. ErrNotFound when repo does
	// not link the blob. The check and the removal are atomic with respect
	// to PutManifest.
	UnlinkBlob(ctx context.Context, s Scope, repo, digest string) error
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
