// Package mavenpackage is the Maven artifacts deployed to a hosted Maven
// registry. kurra is the origin for these: there is no upstream to defer to.
// Every package, version and file belongs to one registry (internal/registries)
// of one tenant, so the same groupId:artifactId in two hosted registries is
// two independent packages. See docs/maven/README.md.
//
// A Maven version is many files PUT one by one (the pom, the jar, sources,
// signatures, checksums), and the client says it is done by uploading
// maven-metadata.xml last. A new version therefore starts staged, invisible to
// readers, and becomes ready when the client that deployed it commits it.
package mavenpackage

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// ErrNotFound is returned by a Store lookup when the requested package,
// version, build or file does not exist.
var ErrNotFound = errors.New("mavenpackage: not found")

// ErrFileExists is returned by ClaimFile when the path is already deployed
// with different bytes in a version that is ready, or the path is new to a
// ready release or snapshot build: a published version never changes.
var ErrFileExists = errors.New("mavenpackage: file already deployed with different content, or not part of the released version")

// ErrUnchanged is returned by ClaimFile when the path is already deployed
// with exactly these bytes. A re-run of an interrupted deploy is therefore
// idempotent; the caller answers success and writes nothing.
var ErrUnchanged = errors.New("mavenpackage: file already deployed with identical content")

// ErrFilePending is returned by ClaimFile when another request holds an
// unfinished claim on the same path.
var ErrFilePending = errors.New("mavenpackage: another deploy of this file is in progress")

// ErrLeaseHeld is returned when the version (or snapshot build) being
// deployed is held by another principal whose writer lease has not expired.
var ErrLeaseHeld = errors.New("mavenpackage: version is being deployed by another principal")

// ErrVersionRemoved is returned when the version was removed or purged: a
// removed release is never deployed again.
var ErrVersionRemoved = errors.New("mavenpackage: version was removed and cannot be deployed again")

// ErrClaimLost is returned by CompleteFile when the file's claim no longer
// exists or now belongs to another request.
var ErrClaimLost = errors.New("mavenpackage: the deploy's claim expired")

// ErrPendingFiles is returned by PromoteVersion when files of the version are
// still being uploaded.
var ErrPendingFiles = errors.New("mavenpackage: files of the version are still being uploaded")

// ErrNotRemoved is returned by a restore or purge of a version that is not
// removed: only removed content can be restored or purged.
var ErrNotRemoved = errors.New("mavenpackage: version is not removed")

// ErrPurged is returned by a restore of a purged version: its content is
// deleted.
var ErrPurged = errors.New("mavenpackage: version was purged")

// ErrRetentionEnded is returned by a restore of a version removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("mavenpackage: the retention period of the removed version has ended")

// PromotionError is returned when a promotion check refuses a version, for
// example because a signature the registry requires is missing. The version
// stays staged.
type PromotionError struct{ Reason string }

func (e *PromotionError) Error() string { return e.Reason }

// PromotionCheck decides whether a version, or one snapshot build of it, may
// become ready, given its complete files. It returns a *PromotionError to
// refuse.
type PromotionCheck func(v Version, files []File) error

// Version states. A version is staged while its first deploy is in flight
// (nothing of it is served), ready once committed, removed after an
// administrator removed it and purged once its content is deleted.
const (
	StateStaged  = "staged"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// File states: pending while its bytes are being written, complete after.
const (
	FileStatePending  = "pending"
	FileStateComplete = "complete"
)

// Snapshot build states.
const (
	BuildStaged = "staged"
	BuildReady  = "ready"
)

// Signature states of a signature file.
const (
	SigUnverified = "unverified"
	SigValid      = "valid"
	SigInvalid    = "invalid"
)

// BlobPrefix is where a registry's files live: content-addressed objects
// under the registry's storage prefix, so purging the registry deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "maven/blobs/sha256/"
}

// BlobKey is the object key of a file with the given sha256 (hex). A key is
// never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the packages, versions and files of a
// purged Maven registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Maven, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Package is one groupId:artifactId of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	GroupID    string
	ArtifactID string
	CreatedAt  time.Time
	// UpdatedAt moves forward on every change to what the package's metadata
	// shows (a version becoming ready or leaving), and by at least a second
	// each time, so the lastUpdated of its maven-metadata.xml only increases.
	UpdatedAt time.Time
}

// Name returns the package's "groupId:artifactId" coordinate.
func (p Package) Name() string { return p.GroupID + ":" + p.ArtifactID }

// Version is one version of a Package.
type Version struct {
	ID string
	// Version is the literal version of the layout path, VersionKey the key
	// versions are unique under (see ParseVersion).
	Version    string
	VersionKey string
	Snapshot   bool
	State      string
	// LeasePrincipal is the principal that holds the staged version, and
	// LeaseExpiresAt when another principal may take it over.
	LeasePrincipal    string
	LeaseExpiresAt    *time.Time
	CommitRequestedAt *time.Time
	PublishedAt       *time.Time
	RemovedAt         *time.Time
	RemovedBy         string
	CreatedAt         time.Time
}

// Build is one timestamped build of a snapshot version. Files of a build are
// served only once the build is ready, so a build in flight never mixes with
// the previous one.
type Build struct {
	ID                string
	Timestamp         string // yyyyMMdd.HHmmss
	Number            int
	State             string
	LeasePrincipal    string
	LeaseExpiresAt    *time.Time
	CommitRequestedAt *time.Time
	PublishedAt       *time.Time
	CreatedAt         time.Time
}

// File is one file of a version: the jar, the pom, a classifier jar, a
// detached signature or a Sigstore bundle. Checksum sidecars are not stored;
// kurra serves the digests it computed from the bytes.
type File struct {
	ID string
	// Path is the repository-relative layout path.
	Path string
	Kind string
	// State is pending or complete.
	State string
	// ContentDigest is the sha256 (hex) of the file and the key of its blob
	// (BlobKey).
	ContentDigest string
	SHA1          string
	MD5           string
	SHA512        string
	SizeBytes     int64
	// BuildID and BuildState are set for a file of a timestamped snapshot
	// build.
	BuildID    string
	BuildState string
	// SigState is the verification result of a signature file, and
	// SigVerifiedDigest the ContentDigest of the file it was judged against.
	// A valid or invalid state means nothing once the covered file has
	// another digest: see SigCurrent.
	SigState          string
	SigVerifiedDigest string
	ClaimedBy         string
	ClaimedAt         time.Time
	CreatedAt         time.Time
}

// SigCurrent reports whether the signature's state was judged against the
// bytes of content as they are now.
func (f File) SigCurrent(content File) bool {
	return f.SigVerifiedDigest == content.ContentDigest
}

// Served reports whether readers see the file: it is complete, its version
// is ready and, for a snapshot build file, the build is ready.
func (f File) Served(v Version) bool {
	return v.State == StateReady && f.State == FileStateComplete && (f.BuildID == "" || f.BuildState == BuildReady)
}

// Plugin is one entry of a group's plugin prefix list (the group-level
// maven-metadata.xml).
type Plugin struct {
	Prefix     string
	ArtifactID string
	Name       string
}

// ClaimRequest is a deploy of one file.
type ClaimRequest struct {
	GroupID    string
	ArtifactID string
	// Version is the literal version and VersionKey its canonical key.
	Version    string
	VersionKey string
	Snapshot   bool
	// Principal identifies who deploys; the writer lease is per principal.
	Principal string
	// File carries the path, kind and the digests computed from the bytes.
	File File
	// Signature, set when File is the content a signature covers, is the
	// verdict on that pair. The claim applies it to the signature's row in
	// the same transaction that changes the content's digest, so no reader
	// or commit sees the new content next to a verdict about the old.
	Signature *SignatureVerdict
	// BuildTimestamp and BuildNumber name the timestamped snapshot build the
	// file belongs to; empty for a release file and a non-unique snapshot
	// file.
	BuildTimestamp string
	BuildNumber    int
	// LeaseTTL is how long the principal holds a staged version after its
	// last write, and ClaimGrace how long an unfinished claim blocks others.
	LeaseTTL   time.Duration
	ClaimGrace time.Duration
}

// SignatureVerdict is the result of verifying a content file against the
// signature stored beside it.
type SignatureVerdict struct {
	// Path is the signature's path and SignatureDigest the digest of the
	// signature bytes that were verified. The verdict applies only while the
	// stored signature still has that digest.
	Path            string
	SignatureDigest string
	// State is SigValid or SigInvalid, judged against the claimed content.
	State string
}

// Claim is a held claim on a file path.
type Claim struct {
	TenantID   string
	RegistryID string
	PackageID  string
	VersionID  string
	// BuildID is set for a file of a snapshot build.
	BuildID string
	FileID  string
	// Token identifies this claim: completing it with a token the row no
	// longer carries is ErrClaimLost.
	Token string
	// VersionState is the state of the version at claim time.
	VersionState string
}

// Completion is the outcome of CompleteFile.
type Completion struct {
	// Promoted is true when this completion made the version (or build)
	// ready, because the client had already committed it.
	Promoted bool
}

// CommitRequest is the client's maven-metadata.xml at the artifact level.
type CommitRequest struct {
	Principal string
	// Versions are the versions the document lists.
	Versions []string
	Check    PromotionCheck
}

// CommitResult says what a commit did to each listed staged version.
type CommitResult struct {
	// Promoted versions are ready now.
	Promoted []string
	// Waiting versions are committed but have files still being uploaded;
	// they become ready when the last one completes.
	Waiting []string
	// Conflicts are staged versions held by another principal.
	Conflicts []string
}

// SnapshotCommit is the client's maven-metadata.xml at the version level of
// a snapshot, naming the build it just deployed.
type SnapshotCommit struct {
	Principal string
	// Timestamp and Number name the build; empty and zero commit the
	// version's own (non-timestamped) files.
	Timestamp string
	Number    int
	Check     PromotionCheck
}

// SnapshotInfo is what the version-level metadata of a snapshot shows: its
// latest ready build and that build's files.
type SnapshotInfo struct {
	Version Version
	Build   Build
	Files   []File
}

// BlobDeleter deletes objects by key, within a registry's storage prefix. It
// is called while the store holds the registry's content lock, so it must not
// call back into the store.
type BlobDeleter func(ctx context.Context, keys []string) error

// Removal is what RemoveVersion did.
type Removal struct {
	Version Version
	// Deleted is true when the rows were deleted outright (a snapshot, or a
	// release that was never available) and false when the release turned
	// removed and was tombstoned.
	Deleted bool
}

// PendingClaim is a file claim still pending, as the reaper lists it.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	GroupID    string
	ArtifactID string
	Version    string
	Path       string
	// Digest is the sha256 (hex) of the content the claim would have stored.
	Digest string
	Since  time.Time
}

// Store persists the packages of hosted Maven registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant
// finds nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no such package.
	GetPackage(ctx context.Context, tenantID, registryID, groupID, artifactID string) (Package, error)

	// ListVersions returns the package and its ready versions, in no
	// particular order, and ErrNotFound if the package has none.
	ListVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string) (Package, []Version, error)

	// ListStagedVersions returns the package's staged versions (none when
	// the package does not exist).
	ListStagedVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string) ([]Version, error)

	// GetVersion returns the version in any state, ErrNotFound if there is
	// none.
	GetVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) (Version, error)

	// GetFile returns the file at path with its version, in any state;
	// callers serve it only if File.Served says so. ErrNotFound if there is
	// no such row.
	GetFile(ctx context.Context, tenantID, registryID, groupID, artifactID, version, path string) (Version, File, error)

	// ListFiles returns the complete files of a version, any build.
	ListFiles(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) ([]File, error)

	// SnapshotInfo returns the latest ready build of a ready snapshot
	// version and its complete files, ErrNotFound if there is none.
	SnapshotInfo(ctx context.Context, tenantID, registryID, groupID, artifactID, version string) (SnapshotInfo, error)

	// ListPlugins returns the plugin prefix entries of a group, ordered by
	// prefix.
	ListPlugins(ctx context.Context, tenantID, registryID, groupID string) ([]Plugin, error)

	// PutPlugins merges plugin prefix entries into a group's list, keyed by
	// prefix.
	PutPlugins(ctx context.Context, tenantID, registryID, groupID string, plugins []Plugin) error

	// ClaimFile starts a deploy of one file in a short transaction: it
	// creates the package, version and (for a timestamped snapshot file)
	// build rows as needed, applies the writer lease and the rules for
	// existing files, and inserts the file as a pending claim. It returns:
	//
	//   ErrVersionRemoved  the version was removed (release tombstones included)
	//   ErrLeaseHeld       another principal holds the staged version or build
	//   ErrUnchanged       the file exists complete with identical bytes
	//   ErrFileExists      the file exists complete with different bytes, or
	//                      is a new path, and its version or build is ready
	//   ErrFilePending     another unfinished claim holds the path
	//
	// A staged version's lease holder may replace its files. A principal may
	// take over a staged version whose lease expired; the stale files are
	// discarded. An unfinished claim older than ClaimGrace is taken over.
	ClaimFile(ctx context.Context, tenantID, registryID string, req ClaimRequest) (Claim, error)

	// CompleteFile marks the claimed file complete. When the client already
	// committed the version (or build) and this was its last pending file,
	// it also makes it ready, unless check refuses. ErrClaimLost if the
	// claim is gone.
	CompleteFile(ctx context.Context, claim Claim, check PromotionCheck) (Completion, error)

	// AbandonFile deletes a claim whose bytes could not be written, and the
	// build, version and package rows when nothing else is left in them.
	AbandonFile(ctx context.Context, claim Claim)

	// SetSignatureState records the verification result of a signature file
	// or Sigstore bundle, judged against the content file with digest
	// contentDigest.
	SetSignatureState(ctx context.Context, tenantID, registryID, fileID, state, contentDigest string) error

	// CommitVersions handles the client's artifact-level maven-metadata.xml:
	// every listed staged version held by the principal is committed, and
	// becomes ready at once if it has no pending file. check may refuse
	// (*PromotionError), which commits nothing.
	CommitVersions(ctx context.Context, tenantID, registryID, groupID, artifactID string, req CommitRequest) (CommitResult, error)

	// CommitSnapshotBuild handles the client's version-level
	// maven-metadata.xml of a snapshot. It returns whether the build became
	// ready and ErrNotFound if the build has no files, ErrLeaseHeld if
	// another principal holds it.
	CommitSnapshotBuild(ctx context.Context, tenantID, registryID, groupID, artifactID, version string, req SnapshotCommit) (promoted bool, err error)

	// PromoteVersion makes a staged version ready on an administrator's
	// say, whatever principal deployed it, including every staged snapshot
	// build. A ready version is returned unchanged. ErrNotFound,
	// ErrVersionRemoved, ErrPendingFiles or a *PromotionError otherwise.
	PromoteVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by string, check PromotionCheck) (Version, error)

	// RemoveVersion removes a version that is not already removed. A ready
	// release turns removed and a permanent tombstone is written on it in the
	// same transaction, so the same version is never deployed again; the
	// content is kept until a purge. A snapshot is ordinary mutable content
	// and a staged release was never available: their rows are deleted, and
	// deleteBlobs (when not nil) then deletes the objects no other file still
	// references. ErrNotFound if there is no such version.
	RemoveVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by, reason string, deleteBlobs BlobDeleter) (Removal, error)

	// RestoreVersion returns a removed release to ready and clears its removed
	// tombstone. The version must have been removed after notBefore
	// (registries.RestoreCutoff): ErrRetentionEnded otherwise, ErrPurged for a
	// purged version and ErrNotRemoved for one that is not removed.
	RestoreVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version string, notBefore time.Time) (Version, error)

	// PurgeVersion marks the removed version purged, keeps a permanent purged
	// tombstone and has deleteBlobs delete the objects (keys within the
	// registry's prefix) no other file of a live version references. Files
	// still being written for the version lose their claim. Purging a purged
	// version repeats the delete, so a purge whose delete failed can be called
	// again. The delete runs under a lock a deploy's claim also takes, so a
	// deploy cannot claim content that is being deleted. ErrNotRemoved for a
	// version that is not removed, ErrNotFound if there is none.
	PurgeVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by string, deleteBlobs BlobDeleter) (Version, error)

	// ListStalePending returns the file claims still pending since before
	// cutoff, oldest first. ReapPending deletes one of them, the build,
	// version and package rows that were left empty and staged, and the
	// objects no other file references; it reports false when the claim was no
	// longer pending or stale. It never changes a ready, removed or purged
	// version.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlobs BlobDeleter) (bool, error)

	// AllVersionsPurged reports whether every version of the artifact
	// ("groupId:artifactId"), in every hosted Maven registry of the tenant, is
	// purged or gone (true also when there is none).
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns an artifact whose lowercase groupId matches one
	// of globs ("*" is any run of characters) in a hosted registry of the
	// tenant's organisation other than excludeRegistryID, which may be
	// another tenant's. An artifact with nothing but purged versions no
	// longer holds its name. It backs the rule that a reservation cannot
	// cover a group another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every row of the registry, for a purged
	// registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
