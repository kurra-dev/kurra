// Package apkpackage is the .apk packages uploaded to a hosted apk registry,
// the repositories they are listed in and the APKINDEX snapshots generated for
// each repository. kurra is the origin for these: there is no upstream to defer
// to. Every package belongs to one registry (internal/registries) of one
// tenant, so the same package in two hosted registries is two independent
// packages. apk has no push protocol, so uploads go through an admin API
// endpoint.
//
// A package is one name, version and architecture. A repository is the unit an
// APKINDEX is generated for: a branch (v3.20, edge), a repository name (main,
// community) and an architecture. A package may be listed in several
// repositories, and a repository lists every version that was published into
// it: apk picks the newest itself.
package apkpackage

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the package, repository or
// snapshot does not exist.
var ErrNotFound = errors.New("apkpackage: not found")

// ErrPackageExists is returned by PublishPackage when a package with this
// name, version and architecture is already published with different content,
// or is already listed in one of the repositories.
var ErrPackageExists = errors.New("apkpackage: package already published")

// ErrPackageRemoved is returned by PublishPackage when the package name and
// version was removed earlier and is never published again.
var ErrPackageRemoved = errors.New("apkpackage: package was removed and cannot be published again")

// ErrNoRepo is returned when a publish names no repository to list the package
// in.
var ErrNoRepo = errors.New("apkpackage: no repository to list the package in")

// ErrNoPending is returned by ActivatePending when the repository has no
// pending snapshot.
var ErrNoPending = errors.New("apkpackage: no snapshot is waiting for a signature")

// ErrStalePending is returned by ActivatePending when the snapshot asked for is
// not the repository's latest pending one: a newer upload replaced it.
var ErrStalePending = errors.New("apkpackage: the snapshot was replaced by a newer one")

// ErrNotRemoved is returned by a restore or purge of a package that is still
// published: only removed packages can be restored or purged.
var ErrNotRemoved = errors.New("apkpackage: package is not removed")

// ErrPurged is returned by a restore of a purged package: its file is deleted.
var ErrPurged = errors.New("apkpackage: package was purged")

// ErrRetentionEnded is returned by a restore of a package removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("apkpackage: the retention period of the removed package has ended")

// ErrBlobMissing is returned by PublishPackageChecked when the package's file
// was no longer stored by the time the package was to be listed, because a
// cleanup deleted it. The caller stores it again and retries.
var ErrBlobMissing = errors.New("apkpackage: the package file is not stored")

// Snapshot states. A repository serves its active snapshot. A snapshot of a
// registry with tenant signing is pending until its signature is uploaded.
const (
	SnapshotPending = "pending"
	SnapshotActive  = "active"
	SnapshotRetired = "retired"
)

// KeepSnapshots is how many of a repository's newest snapshots are kept; older
// retired ones are deleted when a snapshot is saved.
const KeepSnapshots = 3

// RepoRef names a repository: the unit an APKINDEX is generated for.
type RepoRef struct {
	Branch string
	Repo   string
	Arch   string
}

// String renders the repository as branch/repo/arch, the path it is served
// under.
func (r RepoRef) String() string { return r.Branch + "/" + r.Repo + "/" + r.Arch }

// Package is one uploaded .apk.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string

	Name string
	// Version is the pkgver as written, revision included; VersionKey is its
	// canonical form: a registry holds at most one package per name, key and
	// architecture.
	Version    string
	VersionKey string
	Arch       string

	// Checksum is the C: value of the package's index entry.
	Checksum string
	SHA256   string
	// SizeBytes is the size of the .apk file.
	SizeBytes int64
	// StorageKey is the object key of the file. The store derives it from
	// SHA256 on insert.
	StorageKey string
	// SignatureKey is the name of the key that signed the package, "" when it
	// is unsigned.
	SignatureKey string
	// Entry is what the package's APKINDEX stanza is rendered from.
	Entry       apkfile.IndexEntry
	PublishedBy string
	CreatedAt   time.Time

	// RemovedAt and RemovedBy are set while the package is removed or purged;
	// PurgedAt once its file was deleted.
	RemovedAt *time.Time
	RemovedBy string
	PurgedAt  *time.Time
}

// Package states, as the admin API reports them.
const (
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// State is the package's state: ready, removed or purged.
func (p Package) State() string {
	switch {
	case p.PurgedAt != nil:
		return StatePurged
	case p.RemovedAt != nil:
		return StateRemoved
	}
	return StateReady
}

// FileName is the name the package is served under, name-version.apk.
func (p Package) FileName() string { return FileName(p.Name, p.Version) }

// FileName is the file name of a package, name-version.apk.
func FileName(name, version string) string { return name + "-" + version + ".apk" }

// PackageRef names one package: name, version as written (spelling variants of
// one version name the same package) and architecture.
type PackageRef struct {
	Name    string
	Version string
	Arch    string
}

// Ref names the packages of one name and version, whatever their architecture,
// for an administrator's removal, restore or purge. A removal covers every
// architecture, because a removal is tombstoned by name and version.
type Ref struct {
	Name    string
	Version string
}

// VersionKey returns the canonical key of a package version, the form it is
// stored and tombstoned under.
func VersionKey(version string) (string, error) {
	return tombstones.CanonicalVersion(ecosystem.Apk, version)
}

// PoolRegistry is a hosted apk registry whose pool a cleanup looks at.
type PoolRegistry struct {
	TenantID   string
	RegistryID string
}

// Repo is a repository and the change counter of what it lists.
type Repo struct {
	RepoRef
	Generation int64
}

// Snapshot is one generated APKINDEX of a repository.
type Snapshot struct {
	ID         string
	TenantID   string
	RegistryID string
	RepoRef
	// Revision grows with every snapshot of the repository.
	Revision int64
	// BuiltGeneration is the repository's change counter the snapshot was built
	// at.
	BuiltGeneration int64
	// BuiltBlocks fingerprints what the governance blocklist refused when the
	// snapshot was built; its index leaves those packages out.
	BuiltBlocks string
	State       string

	// Content is the unsigned index content segment, which a signature covers.
	ContentSHA256 string
	ContentKey    string
	ContentSize   int64

	// Signed is the final signed APKINDEX.tar.gz, empty while unsigned.
	SignedSHA256 string
	SignedKey    string
	SignedSize   int64
	// SignedBy is the fingerprint of the registered key the signature verified
	// against.
	SignedBy    string
	CreatedAt   time.Time
	ActivatedAt *time.Time
}

// ServedKey is the object key of the file the snapshot serves as
// APKINDEX.tar.gz: the signed index once it exists.
func (s Snapshot) ServedKey() string {
	if s.SignedKey != "" {
		return s.SignedKey
	}
	return s.ContentKey
}

// NewSnapshot is a snapshot to record. The index objects are stored by the
// caller before the snapshot is recorded.
type NewSnapshot struct {
	// BuiltGeneration is the change counter the package list was read at.
	BuiltGeneration int64
	// BuiltBlocks is Snapshot.BuiltBlocks.
	BuiltBlocks string
	// Refresh records the snapshot although the repository's packages did
	// not change, which is how a change to what the blocklist refuses reaches
	// the index. It is recorded only if the repository's newest snapshot still
	// has revision AfterRevision, so concurrent refreshes record one.
	Refresh       bool
	AfterRevision int64
	// Pending records the snapshot as waiting for a signature instead of
	// serving it.
	Pending       bool
	ContentSHA256 string
	ContentKey    string
	ContentSize   int64
}

// SaveResult is the outcome of SaveSnapshot.
type SaveResult struct {
	// Created is false when nothing was recorded because a snapshot built at
	// that counter or a later one exists (or, for a refresh, a snapshot after
	// AfterRevision).
	Created  bool
	Snapshot Snapshot
	// Obsolete are the object keys of deleted snapshots that no remaining
	// snapshot uses; the caller deletes them.
	Obsolete []string
}

// SignedIndex is the signed index that activates a pending snapshot.
type SignedIndex struct {
	SHA256   string
	Key      string
	Size     int64
	SignedBy string
}

// PoolPrefix is where a registry's package files live: content-addressed
// objects under the registry's storage prefix, so purging the registry deletes
// them.
func PoolPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "apk/pool/sha256/"
}

// PoolDigest returns the sha256 (hex) a pool object key of the registry names,
// or "" for any other key.
func PoolDigest(registryID, key string) string {
	d, ok := strings.CutPrefix(key, PoolPrefix(registryID))
	if !ok || d == "" || strings.Contains(d, "/") {
		return ""
	}
	return d
}

// PoolKey is the object key of a package file with the given sha256 (hex). A
// key is never rewritten with different bytes.
func PoolKey(registryID, sha256Hex string) string { return PoolPrefix(registryID) + sha256Hex }

// IndexKey is the object key of a generated index file with the given sha256
// (hex).
func IndexKey(registryID, sha256Hex string) string {
	return registries.StoragePrefix(registryID) + "apk/index/sha256/" + sha256Hex
}

// NewPurgeHook is the hook that deletes the packages and snapshots of a purged
// apk registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Apk, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Store persists the packages, repositories and snapshots of hosted apk
// registries. Every method is scoped to one registry of one tenant; a registry
// id of another tenant finds nothing.
type Store interface {
	// GetPackage returns the package published under the name, version (any
	// spelling of it) and architecture that is not removed, or ErrNotFound.
	GetPackage(ctx context.Context, tenantID, registryID string, ref PackageRef) (Package, error)

	// GetListedPackage returns the package the repository lists under the name
	// and version (any spelling of it), or ErrNotFound. It backs the download
	// of name-version.apk from the repository.
	GetListedPackage(ctx context.Context, tenantID, registryID string, repo RepoRef, name, version string) (Package, error)

	// PublishPackage lists p in each of the repositories, in one transaction
	// under the repositories' locks (taken in a fixed order): it inserts the
	// package unless the same one (same name, version and architecture, same
	// content) is already stored, which makes listing it in another repository
	// a promotion; refuses with ErrPackageExists a package of the same name,
	// version and architecture with other content or one already listed in any
	// of the repositories, and with ErrPackageRemoved a tombstoned one; and
	// grows the change counter of each repository. It returns the package as
	// stored. ErrNoRepo if repos is empty.
	PublishPackage(ctx context.Context, tenantID, registryID string, repos []RepoRef, p Package) (Package, error)

	// PublishPackageChecked is PublishPackage that first calls present, under
	// the registry's content lock that a cleanup of unreferenced files takes
	// exclusively, and refuses with ErrBlobMissing when the package's file is
	// not stored. A file written before the package is listed therefore either
	// is seen by that cleanup as referenced or is reported missing here. A nil
	// present skips the check.
	PublishPackageChecked(ctx context.Context, tenantID, registryID string, repos []RepoRef, p Package, present func(ctx context.Context) (bool, error)) (Package, error)

	// AddToRepo lists a published package in one more repository and grows its
	// change counter. ErrNotFound if the package is not published (a removed
	// one counts as not published), ErrPackageExists if it is already listed.
	AddToRepo(ctx context.Context, tenantID, registryID string, ref PackageRef, repo RepoRef) error

	// RemoveFromRepo stops listing a package in a repository and grows its
	// change counter; the package and its file stay. ErrNotFound if the package
	// is not listed there.
	RemoveFromRepo(ctx context.Context, tenantID, registryID string, ref PackageRef, repo RepoRef) error

	// RemovePackage soft-removes the packages of the name and version, every
	// architecture: they are no longer listed in any repository or served, a
	// permanent removed tombstone is written for the name and version, and the
	// change counter of every repository that listed them grows, all in one
	// transaction. ErrNotFound if there is no such published package.
	RemovePackage(ctx context.Context, tenantID, registryID string, ref Ref, by, reason string) ([]Package, error)

	// RestorePackage brings removed packages back if they were removed after
	// notBefore: the removal tombstone is cleared and they are listed again
	// where they were. ErrNotFound, ErrNotRemoved, ErrPurged or
	// ErrRetentionEnded.
	RestorePackage(ctx context.Context, tenantID, registryID string, ref Ref, notBefore time.Time) ([]Package, error)

	// PurgePackage marks removed packages purged, keeps a permanent purged
	// tombstone and, with the registry's content lock held exclusively,
	// passes the object keys of their files to deleteBlobs unless another
	// package that is not purged has the same content. Purging a purged
	// package repeats the delete. ErrNotFound, or ErrNotRemoved for a
	// published package.
	PurgePackage(ctx context.Context, tenantID, registryID string, ref Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) ([]Package, error)

	// ListPoolRegistries returns up to limit active hosted apk registries
	// whose id sorts after the cursor, in id order.
	ListPoolRegistries(ctx context.Context, after string, limit int) ([]PoolRegistry, error)

	// ReapPool passes to deleteBlobs the object keys of those pool files named
	// by digests (sha256, hex) that no package of the registry that is not
	// purged references, with the registry's content lock held exclusively.
	// It returns the number of keys passed.
	ReapPool(ctx context.Context, tenantID, registryID string, digests []string, deleteBlobs func(ctx context.Context, keys []string) error) (int, error)

	// ListListed returns the packages the repository lists, removed ones left
	// out, in a fixed order (name, canonical version, id).
	ListListed(ctx context.Context, tenantID, registryID string, repo RepoRef) ([]Package, error)

	// ListRepos returns the registry's repositories ordered by branch, repo and
	// architecture.
	ListRepos(ctx context.Context, tenantID, registryID string) ([]Repo, error)

	// GetRepo returns one repository, or ErrNotFound.
	GetRepo(ctx context.Context, tenantID, registryID string, repo RepoRef) (Repo, error)

	// SaveSnapshot records a snapshot of the repository, assigning the next
	// revision, under the repository's lock. It records nothing and reports
	// Created false when a snapshot built at that counter or a later one
	// exists, so concurrent builders produce one snapshot; a Refresh is
	// recorded only after AfterRevision instead. A snapshot that is
	// not pending becomes active and retires the active one; a pending one
	// replaces the repository's earlier pending snapshot, which is retired.
	// Retired snapshots beyond the newest KeepSnapshots are deleted.
	// ErrNotFound if the repository does not exist.
	SaveSnapshot(ctx context.Context, tenantID, registryID string, repo RepoRef, s NewSnapshot) (SaveResult, error)

	// LatestSnapshot returns the repository's snapshot of the highest revision
	// in any state, or ErrNotFound.
	LatestSnapshot(ctx context.Context, tenantID, registryID string, repo RepoRef) (Snapshot, error)

	// ActiveSnapshot returns the snapshot the repository serves, or
	// ErrNotFound.
	ActiveSnapshot(ctx context.Context, tenantID, registryID string, repo RepoRef) (Snapshot, error)

	// PendingSnapshot returns the snapshot waiting for a signature, or
	// ErrNotFound.
	PendingSnapshot(ctx context.Context, tenantID, registryID string, repo RepoRef) (Snapshot, error)

	// RecentSnapshots returns up to limit snapshots of the repository, newest
	// first, in any state.
	RecentSnapshots(ctx context.Context, tenantID, registryID string, repo RepoRef, limit int) ([]Snapshot, error)

	// ActivatePending makes the pending snapshot with the given revision
	// active, recording the signed index that was verified for it and retiring
	// the active one. ErrNoPending if there is no pending snapshot,
	// ErrStalePending if the pending one has another revision.
	ActivatePending(ctx context.Context, tenantID, registryID string, repo RepoRef, revision int64, signed SignedIndex) (Snapshot, error)

	// AllVersionsPurged reports whether every package named name in the
	// hosted apk registries of the tenant is purged. A removed package that
	// can still be restored does not count as purged.
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns a package whose name matches one of globs ("*"
	// is any run of characters) in a hosted apk registry of the tenant's
	// organisation other than excludeRegistryID, which may be another
	// tenant's. A purged package no longer holds its name; a removed one
	// does, since it can be restored. It backs the rule that a reservation
	// cannot cover a name another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every package, repository and snapshot row of
	// the registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
