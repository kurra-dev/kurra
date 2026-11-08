// Package aptpackage is the .deb packages uploaded to a hosted apt registry,
// the suites they are listed in and the Release snapshots generated for each
// suite. kurra is the origin for these: there is no upstream to defer to. Every
// package belongs to one registry (internal/registries) of one tenant, so the
// same package in two hosted registries is two independent packages. apt has no
// push protocol, so uploads go through an admin API endpoint. See
// docs/apt/README.md.
//
// A package is one name, version and architecture. It is listed in suites, each
// under one component. A newer version of the same package and architecture
// listed in a suite supersedes the older listing: the index stops listing the
// old version, but the old file stays stored and served, so a client that
// still holds the older index can finish its install.
package aptpackage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the package, suite or snapshot
// does not exist.
var ErrNotFound = errors.New("aptpackage: not found")

// ErrPackageExists is returned by PublishPackage when a package with this
// name, version and architecture is already published with different content,
// or is already listed in the suite.
var ErrPackageExists = errors.New("aptpackage: package already published")

// ErrPackageRemoved is returned by PublishPackage when the package name,
// version and architecture was removed earlier and is never published again.
var ErrPackageRemoved = errors.New("aptpackage: package was removed and cannot be published again")

// ErrNewerListed is returned by PublishPackage when the suite already lists
// this package and architecture at the same or a newer version.
var ErrNewerListed = errors.New("aptpackage: the suite lists a newer version")

// ErrNoPending is returned by ActivatePending when the suite has no pending
// snapshot.
var ErrNoPending = errors.New("aptpackage: no snapshot is waiting for a signature")

// ErrStalePending is returned by ActivatePending when the snapshot asked for is
// not the suite's latest pending one: a newer upload replaced it.
var ErrStalePending = errors.New("aptpackage: the snapshot was replaced by a newer one")

// ErrNotRemoved is returned by a restore or purge of a package that is still
// published: only removed packages can be restored or purged.
var ErrNotRemoved = errors.New("aptpackage: package is not removed")

// ErrPurged is returned by a restore of a purged package: its file is deleted.
var ErrPurged = errors.New("aptpackage: package was purged")

// ErrRetentionEnded is returned by a restore of a package removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("aptpackage: the retention period of the removed package has ended")

// ErrBlobMissing is returned by PublishPackageChecked when the package's file
// was no longer stored by the time the package was to be listed, because a
// cleanup deleted it. The caller stores it again and retries.
var ErrBlobMissing = errors.New("aptpackage: the package file is not stored")

// NewerListedError is the ErrNewerListed of one publish.
type NewerListedError struct {
	Suite   string
	Version string
}

func (e *NewerListedError) Error() string {
	return fmt.Sprintf("aptpackage: suite %s lists version %s, which is not older", e.Suite, e.Version)
}

func (e *NewerListedError) Is(target error) bool { return target == ErrNewerListed }

// Snapshot states. A suite serves its active snapshot. A snapshot of a registry
// with tenant signing is pending until its signature is uploaded.
const (
	SnapshotPending = "pending"
	SnapshotActive  = "active"
	SnapshotRetired = "retired"
)

// Package is one uploaded .deb.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string

	Name string
	// Version is the Version field as written, epoch included; FileVersion is
	// the same without the epoch, as the file name carries it.
	Version     string
	FileVersion string
	Arch        string
	// VersionKey is the canonical form of the version and architecture
	// (VersionKey): a registry holds at most one package per name and key.
	VersionKey string
	Source     string
	// Control is the package's control paragraph without the fields an index
	// computes.
	Control string

	SHA256, SHA512, MD5 string
	SizeBytes           int64
	PublishedBy         string
	CreatedAt           time.Time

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

// Ref names a package for an administrator's removal, restore or purge: the
// name, the version as written (the epoch counts, spelling variants of one
// version name the same package) and the architecture.
type Ref struct {
	Name    string
	Version string
	Arch    string
}

// VersionKey is the canonical key of the referenced version and architecture.
func (r Ref) VersionKey() (string, error) { return VersionKey(r.Version, r.Arch) }

// PoolRegistry is a hosted apt registry whose pool a cleanup looks at.
type PoolRegistry struct {
	TenantID   string
	RegistryID string
}

// FileName is the name the package is served under, name_version_arch.deb, with
// no epoch.
func (p Package) FileName() string {
	return p.Name + "_" + p.FileVersion + "_" + p.Arch + ".deb"
}

// PoolPath is the path of the package relative to the repository root.
func (p Package) PoolPath() string { return PoolPath(p.Name, p.FileVersion, p.Arch) }

// PoolPath is the pool path of a package: pool/<prefix>/<name>/<file>, where
// the prefix is the first letter of the name, or the first four characters
// for a name that starts with lib.
func PoolPath(name, fileVersion, arch string) string {
	prefix := name[:1]
	if strings.HasPrefix(name, "lib") && len(name) > 3 {
		prefix = name[:4]
	}
	return "pool/" + prefix + "/" + name + "/" + name + "_" + fileVersion + "_" + arch + ".deb"
}

// Listed is a package as listed in a suite.
type Listed struct {
	Package
	Component string
}

// Suite is a suite and the change counter of what it lists.
type Suite struct {
	Name       string
	Generation int64
}

// IndexFile is one index file a Release file lists, with its checksums. Path
// is relative to dists/<suite>/.
type IndexFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	SHA512 string `json:"sha512"`
	Size   int64  `json:"size"`
}

// Snapshot is one generated Release file of a suite.
type Snapshot struct {
	ID         string
	TenantID   string
	RegistryID string
	Suite      string
	// Revision grows with every snapshot of the suite.
	Revision int64
	// BuiltGeneration is the suite's change counter the snapshot was built at.
	BuiltGeneration int64
	// BuiltBlocks fingerprints what the governance blocklist refused when the
	// snapshot was built; its indexes leave those packages out.
	BuiltBlocks   string
	State         string
	Release       []byte
	ReleaseSHA256 string
	// Date is the Release file's Date field and ValidUntil its Valid-Until,
	// when it has one.
	Date       time.Time
	ValidUntil *time.Time
	Files      []IndexFile
	// ReleaseGPG is the tenant's armored detached signature of Release and
	// InRelease its cleartext signed copy, as uploaded; either may be empty.
	ReleaseGPG  []byte
	InRelease   []byte
	SignedBy    string
	CreatedAt   time.Time
	ActivatedAt *time.Time
}

// Built is what a snapshot's builder renders for the revision it was given.
type Built struct {
	Release    []byte
	Date       time.Time
	ValidUntil *time.Time
	Files      []IndexFile
}

// NewSnapshot is a snapshot to record.
type NewSnapshot struct {
	// BuiltGeneration is the change counter the package list was read at.
	BuiltGeneration int64
	// BuiltBlocks is Snapshot.BuiltBlocks.
	BuiltBlocks string
	// Refresh records the snapshot although the suite's packages did not
	// change, which is how a Valid-Until period is renewed and how a change
	// to what the blocklist refuses reaches the indexes. It is recorded
	// only if the suite's newest snapshot still has revision AfterRevision, so
	// concurrent refreshes record one.
	Refresh       bool
	AfterRevision int64
	// Pending records the snapshot as waiting for a signature instead of
	// serving it.
	Pending bool
	// Build renders the Release file for the revision the store assigned.
	// notBefore is the Date of the suite's newest snapshot, or zero: the new
	// Date must be later, because apt keeps its cached lists when it is shown
	// an older Release.
	Build func(revision int64, notBefore time.Time) (Built, error)
}

// VersionKey returns the canonical key of a package, the form it is stored and
// tombstoned under.
func VersionKey(version, arch string) (string, error) {
	return tombstones.CanonicalVersion(ecosystem.Apt, version+"/"+arch)
}

// PoolPrefix is where a registry's package files live: content-addressed
// objects under the registry's storage prefix, so purging the registry deletes
// them.
func PoolPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "apt/pool/sha256/"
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
	return registries.StoragePrefix(registryID) + "apt/index/sha256/" + sha256Hex
}

// NewPurgeHook is the hook that deletes the packages and snapshots of a purged
// apt registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Apt, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Store persists the packages, suites and snapshots of hosted apt registries.
// Every method is scoped to one registry of one tenant; a registry id of
// another tenant finds nothing.
type Store interface {
	// GetPackage returns the package served under the file name
	// name_version_arch.deb (version without epoch), or ErrNotFound.
	GetPackage(ctx context.Context, tenantID, registryID, name, fileVersion, arch string) (Package, error)

	// PublishPackage lists p in the suite under the component, in one
	// transaction under the suite's lock: it inserts the package unless the
	// same one (same name, version and architecture, same content) is already
	// stored, which makes listing it in another suite a promotion; refuses with
	// ErrPackageExists a package of the same name and version with other
	// content or one already listed in the suite, with ErrPackageRemoved a
	// tombstoned one and with ErrNewerListed (a *NewerListedError) when the
	// suite lists the same package and architecture at the same or a newer
	// version; supersedes the older listings of the package in the suite; and
	// grows the suite's change counter. It returns the package as stored and
	// the versions it superseded.
	PublishPackage(ctx context.Context, tenantID, registryID, suite, component string, p Package) (Package, []string, error)

	// PublishPackageChecked is PublishPackage that first calls present, under
	// the registry's content lock that a cleanup of unreferenced files takes
	// exclusively, and refuses with ErrBlobMissing when the package's file is
	// not stored. A file written before the package is listed therefore either
	// is seen by that cleanup as referenced or is reported missing here. A nil
	// present skips the check.
	PublishPackageChecked(ctx context.Context, tenantID, registryID, suite, component string, p Package, present func(ctx context.Context) (bool, error)) (Package, []string, error)

	// RemovePackage soft-removes the package: it is no longer listed in any
	// suite or served, a permanent removed tombstone is written for its name,
	// version and architecture, and the change counter of every suite that
	// listed it grows, all in one transaction. ErrNotFound if there is no
	// such published package.
	RemovePackage(ctx context.Context, tenantID, registryID string, ref Ref, by, reason string) (Package, error)

	// RestorePackage brings a removed package back if it was removed after
	// notBefore: its removal tombstone is cleared and it is listed again where
	// it was, unless the suite lists a newer version, in which case it is
	// served but superseded. ErrNotFound, ErrNotRemoved, ErrPurged or
	// ErrRetentionEnded.
	RestorePackage(ctx context.Context, tenantID, registryID string, ref Ref, notBefore time.Time) (Package, error)

	// PurgePackage marks a removed package purged, keeps a permanent purged
	// tombstone and, with the registry's content lock held exclusively,
	// passes the object key of its file to deleteBlobs unless another package
	// that is not purged has the same content. Purging a purged package
	// repeats the delete. ErrNotFound, or ErrNotRemoved for a published
	// package.
	PurgePackage(ctx context.Context, tenantID, registryID string, ref Ref, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, error)

	// ListPoolRegistries returns up to limit active hosted apt registries
	// whose id sorts after the cursor, in id order.
	ListPoolRegistries(ctx context.Context, after string, limit int) ([]PoolRegistry, error)

	// ReapPool passes to deleteBlobs the object keys of those pool files named
	// by digests (sha256, hex) that no package of the registry that is not
	// purged references, with the registry's content lock held exclusively.
	// It returns the number of keys passed.
	ReapPool(ctx context.Context, tenantID, registryID string, digests []string, deleteBlobs func(ctx context.Context, keys []string) error) (int, error)

	// ListListed returns the packages the suite lists, superseded ones left
	// out, in a fixed order (name, architecture, component, id).
	ListListed(ctx context.Context, tenantID, registryID, suite string) ([]Listed, error)

	// ListMembers is ListListed with the superseded packages too: every
	// package the suite lists or listed before a newer version superseded it,
	// removed ones left out, in the same order.
	ListMembers(ctx context.Context, tenantID, registryID, suite string) ([]Listed, error)

	// ListSuites returns the registry's suites ordered by name.
	ListSuites(ctx context.Context, tenantID, registryID string) ([]Suite, error)

	// GetSuite returns one suite, or ErrNotFound.
	GetSuite(ctx context.Context, tenantID, registryID, suite string) (Suite, error)

	// SaveSnapshot records a snapshot of the suite, assigning the next
	// revision, under the suite's lock. It reports false and records nothing
	// when a snapshot built at that counter or a later one exists (unless the
	// snapshot refreshes), so concurrent builders produce one snapshot. A
	// snapshot that is not pending becomes active and retires the active one;
	// a pending one replaces the suite's earlier pending snapshot, which is
	// retired.
	SaveSnapshot(ctx context.Context, tenantID, registryID, suite string, s NewSnapshot) (Snapshot, bool, error)

	// LatestSnapshot returns the suite's snapshot of the highest revision in
	// any state, or ErrNotFound.
	LatestSnapshot(ctx context.Context, tenantID, registryID, suite string) (Snapshot, error)

	// ActiveSnapshot returns the snapshot the suite serves, or ErrNotFound.
	ActiveSnapshot(ctx context.Context, tenantID, registryID, suite string) (Snapshot, error)

	// PendingSnapshot returns the snapshot waiting for a signature, or
	// ErrNotFound.
	PendingSnapshot(ctx context.Context, tenantID, registryID, suite string) (Snapshot, error)

	// RecentSnapshots returns up to limit snapshots of the suite, newest
	// first, in any state.
	RecentSnapshots(ctx context.Context, tenantID, registryID, suite string, limit int) ([]Snapshot, error)

	// ActivatePending makes the pending snapshot with the given revision
	// active, storing the signatures that were verified for it and retiring
	// the active one. ErrNoPending if there is no pending snapshot,
	// ErrStalePending if the pending one has another revision.
	ActivatePending(ctx context.Context, tenantID, registryID, suite string, revision int64, releaseGPG, inRelease []byte, signedBy string) (Snapshot, error)

	// AllVersionsPurged reports whether every package named name in the
	// hosted apt registries of the tenant is purged. A removed package that
	// can still be restored does not count as purged.
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns a package whose name matches one of globs ("*"
	// is any run of characters) in a hosted apt registry of the tenant's
	// organisation other than excludeRegistryID, which may be another
	// tenant's. A purged package no longer holds its name; a removed one
	// does, since it can be restored. It backs the rule that a reservation cannot cover a name
	// another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every package, suite and snapshot row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
