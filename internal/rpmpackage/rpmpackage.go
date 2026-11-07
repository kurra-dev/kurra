// Package rpmpackage is the RPM packages uploaded to a hosted RPM registry and
// the repodata snapshots generated from them. kurra is the origin for these:
// there is no upstream to defer to. Every package belongs to one registry
// (internal/registries) of one tenant, so the same package in two hosted
// registries is two independent packages. yum and dnf have no push protocol,
// so uploads go through an admin API endpoint. See docs/rpm/README.md.
//
// A package is one NEVRA (name, epoch, version, release, architecture). Unlike
// most ecosystems there is no package-level row: repodata's primary.xml lists
// every NEVRA as its own element. Uniqueness ignores the epoch, because the
// file name dnf downloads never carries it.
package rpmpackage

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the package or snapshot does
// not exist (or the package is not ready).
var ErrNotFound = errors.New("rpmpackage: not found")

// ErrPackageExists is returned by PublishPackage when a package with this
// name, version, release and architecture is already published, under any
// epoch: they share one file name and one blob key.
var ErrPackageExists = errors.New("rpmpackage: package already published")

// ErrPackagePending is returned by PublishPackage when another upload of the
// same package holds the claim and has not finished.
var ErrPackagePending = errors.New("rpmpackage: another upload of this package is in progress")

// ErrPackageRemoved is returned by PublishPackage when the package was removed
// (or purged) earlier: the same name, version, release and architecture is
// never published again.
var ErrPackageRemoved = errors.New("rpmpackage: package was removed and cannot be published again")

// ErrClaimLost is returned by PublishPackage when the upload's pending claim
// disappeared before the upload finished. Nothing was published.
var ErrClaimLost = errors.New("rpmpackage: the upload took too long and its claim expired")

// ErrNoPending is returned by ActivatePending when the registry has no pending
// snapshot.
var ErrNoPending = errors.New("rpmpackage: no snapshot is waiting for a signature")

// ErrStalePending is returned by ActivatePending when the snapshot asked for
// is not the registry's latest pending one: a newer upload replaced it.
var ErrStalePending = errors.New("rpmpackage: the snapshot was replaced by a newer one")

// ErrNotRemoved is returned by a restore or purge of a package that is still
// published: only removed content can be restored or purged.
var ErrNotRemoved = errors.New("rpmpackage: package is not removed")

// ErrPurged is returned by a restore of a purged package: its file is deleted.
var ErrPurged = errors.New("rpmpackage: package was purged")

// ErrRetentionEnded is returned by a restore of a package removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("rpmpackage: the retention period of the removed package has ended")

// Package states. A package is pending while its upload is in flight (the row
// is the claim on the file name), ready once published, removed after a soft
// removal and purged once its content is deleted. Repodata lists, and
// downloads serve, only ready packages.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// Snapshot states. A registry serves its active snapshot. A snapshot of a
// registry with tenant signing is pending until its signature is uploaded.
const (
	SnapshotPending = "pending"
	SnapshotActive  = "active"
	SnapshotRetired = "retired"
)

// DependencyFlag is rpm's comparator for a dependency entry, as a short label
// rather than rpm's own bitmask.
type DependencyFlag string

const (
	FlagNone           DependencyFlag = ""
	FlagEqual          DependencyFlag = "EQ"
	FlagLesser         DependencyFlag = "LT"
	FlagGreater        DependencyFlag = "GT"
	FlagLesserOrEqual  DependencyFlag = "LE"
	FlagGreaterOrEqual DependencyFlag = "GE"
)

// Dependency is one Provides, Requires, Conflicts, Obsoletes or weak
// dependency entry, read from the uploaded file's header.
type Dependency struct {
	Name    string         `json:"name"`
	Flags   DependencyFlag `json:"flags,omitempty"`
	Epoch   int            `json:"epoch,omitempty"`
	Version string         `json:"version,omitempty"`
	Release string         `json:"release,omitempty"`
	// Pre marks a requirement needed before the package's scripts run
	// (primary.xml's pre="1").
	Pre bool `json:"pre,omitempty"`
}

// File kinds of a File.
const (
	FileRegular = ""
	FileDir     = "dir"
	FileGhost   = "ghost"
)

// File is one entry of the package's file list.
type File struct {
	Path string `json:"path"`
	Kind string `json:"kind,omitempty"`
}

// ChangelogEntry is one %changelog entry.
type ChangelogEntry struct {
	Time   int64  `json:"time"`
	Author string `json:"author"`
	Text   string `json:"text"`
}

// Package is one uploaded RPM file.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string

	Name    string
	Epoch   int
	Version string
	Release string
	Arch    string
	// VersionKey is the canonical form of version-release/arch (VersionKey):
	// a registry holds at most one package per name and key.
	VersionKey string

	Summary     string
	Description string
	License     string
	Vendor      string
	Packager    string
	URL         string
	SourceRPM   string
	BuildTime   time.Time
	// SizeInstalled is the installed (uncompressed) size in bytes, distinct
	// from SizeBytes, the .rpm file's own size.
	SizeInstalled int64
	ArchiveSize   int64
	// HeaderStart and HeaderEnd are the main header's byte range in the file.
	HeaderStart, HeaderEnd int64

	Provides, Requires, Conflicts, Obsoletes    []Dependency
	Recommends, Suggests, Supplements, Enhances []Dependency
	Files                                       []File
	Changelog                                   []ChangelogEntry

	// ContentDigest is the sha256 of the .rpm and the key of its blob
	// (BlobKey), always computed from the uploaded bytes.
	ContentDigest string
	SizeBytes     int64
	// SignedBy lists the key ids of the signatures that verified against the
	// registry's keys; empty for an unsigned package.
	SignedBy    string
	PublishedBy string

	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
}

// FileName is the name the package is served under, name-version-release.arch.rpm;
// the epoch is left out, as in every rpm repository.
func (p Package) FileName() string {
	return p.Name + "-" + p.Version + "-" + p.Release + "." + p.Arch + ".rpm"
}

// Ref names one package: name, epoch, version, release and architecture.
// Version, release and architecture are matched in their canonical form, so
// "1.02" and "1.2" name the same package; the epoch is compared as it is
// stored, with 0 for a package that has none.
type Ref struct {
	Name    string
	Epoch   int
	Version string
	Release string
	Arch    string
}

// VersionKey is the canonical version-release/arch key of the reference.
func (r Ref) VersionKey() (string, error) {
	return VersionKey(r.Version, r.Release, r.Arch)
}

// PendingClaim is a package row still pending, as the reaper lists it.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	Name       string
	Version    string
	Release    string
	Arch       string
	// Digest is the sha256 of the .rpm the claim would have stored.
	Digest string
	Since  time.Time
}

// Snapshot is one generated repomd.xml. The metadata files it names are
// stored under the registry's prefix, by checksum.
type Snapshot struct {
	ID         string
	TenantID   string
	RegistryID string
	// Revision grows with every snapshot of the registry; repomd.xml's
	// revision element carries it.
	Revision int64
	// BuiltGeneration is the registry's change counter the snapshot was built
	// at.
	BuiltGeneration int64
	// BuiltBlocks fingerprints what the governance blocklist refused when the
	// snapshot was built; its repodata leaves those packages out.
	BuiltBlocks  string
	State        string
	Repomd       []byte
	RepomdSHA256 string
	// Signature is the tenant's detached signature of Repomd as uploaded, set
	// once the snapshot is active under tenant signing.
	Signature   []byte
	SignedBy    string
	CreatedAt   time.Time
	ActivatedAt *time.Time
}

// NewSnapshot is a snapshot to record.
type NewSnapshot struct {
	// BuiltGeneration is the change counter the package list was read at.
	BuiltGeneration int64
	// BuiltBlocks is Snapshot.BuiltBlocks.
	BuiltBlocks string
	// Refresh records the snapshot although the registry's packages did not
	// change, which is how a change to what the blocklist refuses reaches the
	// repodata. It advances the change counter and is recorded only if the
	// counter is still BuiltGeneration and the newest snapshot still has
	// revision AfterRevision, so concurrent refreshes record one.
	Refresh       bool
	AfterRevision int64
	// Pending records the snapshot as waiting for a signature instead of
	// serving it.
	Pending bool
	// Build renders repomd.xml for the revision the store assigned.
	Build func(revision int64) (repomd []byte, sha256Hex string, err error)
}

// VersionKey returns the canonical key of a package, the form it is stored
// and tombstoned under. The epoch is left out on purpose.
func VersionKey(version, release, arch string) (string, error) {
	return tombstones.CanonicalVersion(ecosystem.RPM, version+"-"+release+"/"+arch)
}

// TombstoneVersion is the version string a package is tombstoned under.
func TombstoneVersion(version, release, arch string) string {
	return version + "-" + release + "/" + arch
}

// BlobPrefix is where a registry's package files live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "rpm/blobs/sha256/"
}

// BlobKey is the object key of a package file with the given sha256 (hex). A
// key is never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// MetadataKey is the object key of a generated repodata file, named as it is
// served (checksum-type.xml.gz).
func MetadataKey(registryID, fileName string) string {
	return registries.StoragePrefix(registryID) + "rpm/repodata/" + fileName
}

// NewPurgeHook is the hook that deletes the packages and snapshots of a purged
// RPM registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.RPM, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Store persists the packages and snapshots of hosted RPM registries. Every
// method is scoped to one registry of one tenant; a registry id of another
// tenant finds nothing.
type Store interface {
	// ListReady returns the ready packages in a fixed order (name, epoch,
	// version, release, architecture, id), the order repodata lists them in.
	ListReady(ctx context.Context, tenantID, registryID string) ([]Package, error)

	// GetReady returns the ready package served under the file name
	// name-version-release.arch.rpm, or ErrNotFound.
	GetReady(ctx context.Context, tenantID, registryID, name, version, release, arch string) (Package, error)

	// PublishPackage publishes p in three steps. It returns ErrPackageExists
	// if a package of the same file name is published, ErrPackagePending if
	// another upload holds its claim and ErrPackageRemoved if it was removed
	// or purged, without calling store.
	//
	// First a short transaction inserts p as a pending row: the unique key is
	// the claim, so a concurrent upload of the same package is refused at
	// once. Then, outside any transaction, store writes the file. Then a
	// second short transaction turns the row ready and bumps the registry's
	// change counter. If store fails the claim is deleted (store must clean up
	// its own partial write). A crash leaves a pending row.
	PublishPackage(ctx context.Context, tenantID, registryID string, p Package, store func(ctx context.Context) error) (Package, error)

	// Generation is the registry's change counter, 0 before any package was
	// published.
	Generation(ctx context.Context, tenantID, registryID string) (int64, error)

	// CoveredGeneration is the highest change counter any snapshot of the
	// registry was built at, -1 when it has none.
	CoveredGeneration(ctx context.Context, tenantID, registryID string) (int64, error)

	// SaveSnapshot records a snapshot built at s.BuiltGeneration, assigning
	// the next revision. It reports false and records nothing when a snapshot
	// built at that counter or a later one exists, so concurrent builders
	// produce one snapshot; a Refresh is recorded as NewSnapshot.Refresh
	// says. A snapshot that is not pending becomes active and
	// retires the active one; a pending one replaces the registry's earlier
	// pending snapshot, which is retired.
	SaveSnapshot(ctx context.Context, tenantID, registryID string, s NewSnapshot) (Snapshot, bool, error)

	// ActiveSnapshot returns the snapshot the registry serves, or ErrNotFound.
	ActiveSnapshot(ctx context.Context, tenantID, registryID string) (Snapshot, error)

	// PendingSnapshot returns the snapshot waiting for a signature, or
	// ErrNotFound.
	PendingSnapshot(ctx context.Context, tenantID, registryID string) (Snapshot, error)

	// RecentSnapshots returns up to limit snapshots, newest first, in any
	// state.
	RecentSnapshots(ctx context.Context, tenantID, registryID string, limit int) ([]Snapshot, error)

	// ActivatePending makes the pending snapshot with the given revision
	// active, storing the signature that was verified for it and retiring the
	// active one. ErrNoPending if there is no pending snapshot, ErrStalePending
	// if the pending one has another revision.
	ActivatePending(ctx context.Context, tenantID, registryID string, revision int64, signature []byte, signedBy string) (Snapshot, error)

	// RemovePackage soft-removes the ready package ref names. The row turns
	// removed, a permanent removed tombstone is written on the name and the
	// canonical version-release/arch in the same transaction, and the
	// registry's change counter grows so the next snapshot leaves the package
	// out. The file is kept. ErrNotFound if there is no ready package of that
	// name, version, release, architecture and epoch, which includes one
	// removed already.
	RemovePackage(ctx context.Context, tenantID, registryID string, ref Ref, by, reason string) (Package, error)

	// RestorePackage returns a removed package to ready, clears its removed
	// tombstone and grows the change counter. The package must have been
	// removed after notBefore (registries.RestoreCutoff): ErrRetentionEnded
	// otherwise, ErrPurged for a purged package and ErrNotRemoved for one
	// that is not removed.
	RestorePackage(ctx context.Context, tenantID, registryID string, ref Ref, notBefore time.Time) (Package, error)

	// PurgePackage marks the removed package purged, keeps a permanent purged
	// tombstone and has deleteBlobs delete the file (object keys within the
	// registry's prefix) unless another package row still references the same
	// content. Purging a purged package repeats the delete, so a purge whose
	// delete failed can be called again. The delete runs under a lock an
	// upload's claim also takes, so an upload cannot claim a file that is being
	// deleted. ErrNotRemoved for a published package, ErrNotFound if there is
	// none.
	PurgePackage(ctx context.Context, tenantID, registryID string, ref Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, error)

	// ListStalePending returns the pending claims older than cutoff, oldest
	// first. ReapPending deletes one of them and the file no other package
	// references; it reports false when the claim was no longer pending or
	// stale. It never touches a ready, removed or purged row.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)

	// AllVersionsPurged reports whether every package named name, in every
	// hosted RPM registry of the tenant, is purged (true also when there is
	// none).
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns a package whose name matches one of globs ("*"
	// is any run of characters) in a hosted RPM registry of the tenant's
	// organisation other than excludeRegistryID, which may be another
	// tenant's. A name whose packages are all purged no longer holds it. It
	// backs the rule that a reservation cannot cover a name another hosted
	// registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every package, snapshot and counter row of
	// the registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
