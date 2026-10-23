// Package pypipackage is the PyPI projects uploaded to a hosted PyPI
// registry. kurra is the origin for these: there is no upstream to defer to.
// Every project, release and file belongs to one registry
// (internal/registries) of one tenant, so the same project name in two
// hosted registries is two independent projects.
//
// A project (Package) has releases, one per PEP 440 version, and a release
// has files: a PyPI release is typically an sdist plus one or more wheels,
// uploaded independently. See docs/pypi/README.md.
package pypipackage

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// ErrNotFound is returned by a Store lookup when the requested project,
// release or file doesn't exist (or isn't ready).
var ErrNotFound = errors.New("pypipackage: not found")

// ErrFileExists is returned by PutFile when the filename is already uploaded
// with different content: PyPI files are immutable once uploaded.
var ErrFileExists = errors.New("pypipackage: file already exists with different content")

// ErrFileIdentical is returned by PutFile when the filename is already
// uploaded with the same sha256. Nothing was written and the upload is a
// successful no-op, as on PyPI; the returned File is the existing one.
var ErrFileIdentical = errors.New("pypipackage: identical file already uploaded")

// ErrFilePending is returned by PutFile when another upload of the same
// filename is in flight and holds the claim. The client should retry.
var ErrFilePending = errors.New("pypipackage: another upload of this file is in progress")

// ErrFileRemoved is returned by PutFile when the filename belonged to a file
// that was removed or purged: a filename is never reused.
var ErrFileRemoved = errors.New("pypipackage: filename was used by a file that has been removed")

// ErrReleaseRemoved is returned by PutFile when the release was removed or
// purged: lockfiles may pin it, so the same version is never uploaded again.
var ErrReleaseRemoved = errors.New("pypipackage: release was removed and cannot be uploaded to again")

// ErrSdistExists is returned by PutFile when the release already has a
// source distribution.
var ErrSdistExists = errors.New("pypipackage: release already has an sdist")

// ErrClaimLost is returned by PutFile when the upload's pending claim was
// reaped before the upload finished. Nothing was published.
var ErrClaimLost = errors.New("pypipackage: the upload took too long and its claim expired")

// ErrNotRemoved is returned by a restore or purge of content that is not in
// the state the operation needs (restoring something still live, purging
// something that is not removed yet).
var ErrNotRemoved = errors.New("pypipackage: content is not removed")

// ErrPurged is returned by a restore of content that was purged.
var ErrPurged = errors.New("pypipackage: content was purged")

// ErrRetentionEnded is returned by a restore of content removed before the
// retention cutoff.
var ErrRetentionEnded = errors.New("pypipackage: the retention period of the removed content has ended")

// ErrReleaseNotActive is returned by a restore of a single file whose
// release is itself removed: the release is restored instead.
var ErrReleaseNotActive = errors.New("pypipackage: the file's release is removed")

// File and release states. A file is pending while its upload is in flight
// (the row is the claim on the filename), ready once uploaded, removed after
// a soft removal and purged once its content is deleted. A release is active
// until removed.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"

	ReleaseActive  = "active"
	ReleaseRemoved = "removed"
	ReleasePurged  = "purged"
)

// File types of an upload.
const (
	FileTypeSdist = "sdist"
	FileTypeWheel = "bdist_wheel"
)

// pep503NonAlnum matches PEP 503's "run of -, _, or ." separator.
var pep503NonAlnum = regexp.MustCompile(`[-_.]+`)

// NormalizeName applies PEP 503's project-name normalization: lowercase,
// every run of -/_/. collapsed to a single -. PyPI treats two names
// differing only in case or separator choice as the same project; every
// Store lookup is keyed by this, never the display name an upload declared.
func NormalizeName(name string) string {
	return pep503NonAlnum.ReplaceAllString(strings.ToLower(name), "-")
}

// BlobPrefix is where a registry's file contents live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "pypi/blobs/sha256/"
}

// BlobKey is the object key of content with the given sha256 (hex). Two
// files with the same bytes share one object, and a key is never rewritten
// with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// Package is one PyPI project of a hosted registry.
type Package struct {
	ID             string
	TenantID       string
	RegistryID     string
	NormalizedName string // PEP 503-normalized: the lookup key
	DisplayName    string // as the first upload declared it
	// Revision counts the writes to the project (upload, removal, yank,
	// unyank): it changes whenever the index could, so it keys the index's
	// ETag without reading the files.
	Revision  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Release is one version of a project.
type Release struct {
	ID               string
	PackageID        string
	Version          string // the spelling the first upload used
	CanonicalVersion string // tombstones.CanonicalVersion: "1.0" and "1.0.0" share it
	State            string
	// Yanked is PEP 592's flag, set on the release and shown on each of its
	// files: they stay listed and downloadable.
	Yanked       bool
	YankedReason string
	YankedAt     *time.Time
	YankedBy     string
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// File is one uploaded file (an sdist or a wheel) of a release.
type File struct {
	ID        string
	ReleaseID string
	// Version is the version as this upload spelled it; CanonicalVersion is
	// its canonical form, which picks the release.
	Version          string
	CanonicalVersion string
	Filename         string
	FileType         string // FileTypeSdist or FileTypeWheel
	PyVersion        string
	// Metadata is the upload form's own fields (summary/author/classifiers/
	// requires_dist/...) verbatim, minus the file content, the routing
	// fields and the client-declared digests.
	Metadata map[string]any
	// SHA256, MD5 and Blake2b256 are hex digests computed from the stored
	// bytes, never taken from the client.
	SHA256         string
	MD5            string
	Blake2b256     string
	SizeBytes      int64
	RequiresPython string
	UploadTime     time.Time
	// Yanked and YankedReason are the release's PEP 592 flag as of the read;
	// the store takes them from the release, never from the file row.
	Yanked       bool
	YankedReason string
	// HasMetadata says the file's core metadata (a wheel's METADATA) was
	// stored; MetadataSHA256 is its digest and blob key.
	HasMetadata    bool
	MetadataSHA256 string
	// ProvenanceSHA256 is the digest and blob key of the PEP 740
	// attestations the upload carried, empty when it carried none.
	ProvenanceSHA256 string
	UploadedBy       string
	State            string
	PendingSince     *time.Time
	RemovedAt        *time.Time
	RemovedBy        string
	CreatedAt        time.Time
}

// BlobKey is the object key of the file's content in its registry.
func (f File) BlobKey(registryID string) string { return BlobKey(registryID, f.SHA256) }

// MetadataKey is the object key of the file's core metadata.
func (f File) MetadataKey(registryID string) string { return BlobKey(registryID, f.MetadataSHA256) }

// ProvenanceKey is the object key of the file's attestations.
func (f File) ProvenanceKey(registryID string) string { return BlobKey(registryID, f.ProvenanceSHA256) }

// PendingClaim is a file row left pending by an upload.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	Name       string // normalized
	Filename   string
	Version    string
	Since      time.Time
}

// Store persists the PyPI projects of hosted registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant
// finds nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no project named
	// normalizedName.
	GetPackage(ctx context.Context, tenantID, registryID, normalizedName string) (Package, error)

	// ListFiles returns the ready files of every release, oldest first, to
	// build the simple index. ErrNotFound if the project itself doesn't
	// exist; a project whose files were all removed exists with none.
	ListFiles(ctx context.Context, tenantID, registryID, normalizedName string) ([]File, error)

	// GetFile returns the ready file named filename, and ErrNotFound for any
	// other state or a file that doesn't exist.
	GetFile(ctx context.Context, tenantID, registryID, normalizedName, filename string) (File, error)

	// PutFile uploads f in three steps. First a short transaction creates
	// the project and release rows if needed, locks them, and inserts f as a
	// pending row: the unique filename is the claim. Then, outside any
	// transaction, store writes the content. Then a second short
	// transaction locks the release again and turns the row ready.
	//
	// The claim step answers without calling store: ErrFileIdentical (the
	// file is ready with the same sha256; the existing file is returned),
	// ErrFileExists (ready, different sha256), ErrFilePending (another upload
	// holds the claim), ErrFileRemoved, ErrReleaseRemoved (the release was
	// removed, or its version tombstoned) and ErrSdistExists. If store fails
	// the claim is deleted. A crash, or a failure of the last step, leaves a
	// pending row, which answers ErrFilePending until it is cleaned up. If the release is
	// removed while store runs, the file becomes removed and the upload
	// fails with ErrReleaseRemoved.
	PutFile(ctx context.Context, tenantID, registryID, normalizedName, displayName string, f File, store func(ctx context.Context) error) (Package, File, error)

	// ListPackages returns every project of the registry, including those
	// whose releases were all removed, ordered by normalized name, for the
	// simple index's root page.
	ListPackages(ctx context.Context, tenantID, registryID string) ([]Package, error)

	// SetYanked sets (or clears) PEP 592's yank flag on the release whose
	// canonical version is that of version (any spelling) and bumps the
	// project's revision. Setting a flag a release already has is a no-op
	// that reports changed false. ErrNotFound if there is no active release.
	// The files, their content and the release's state are untouched.
	SetYanked(ctx context.Context, tenantID, registryID, normalizedName, version string, yanked bool, reason, by string) (rel Release, changed bool, err error)

	// RemoveRelease soft-removes the release whose canonical version is that
	// of version (any spelling): the release and its ready files turn
	// removed and a removed tombstone is written, in one transaction. The
	// content is kept. ErrNotFound if there is no active release.
	RemoveRelease(ctx context.Context, tenantID, registryID, normalizedName, version, by, reason string) (int, error)

	// RemovePackage removes every active release of the project as
	// RemoveRelease does, in one transaction, and returns them with the
	// number of files removed. The project row stays, so the name remains
	// the registry's. ErrNotFound if there is no active release.
	RemovePackage(ctx context.Context, tenantID, registryID, normalizedName, by, reason string) ([]Release, int, error)

	// RemoveFile soft-removes one ready file and bumps the project's
	// revision. The filename stays recorded for good, so it is never
	// uploaded again, and the release stays. Content is kept. ErrNotFound if
	// there is no ready file of that name.
	RemoveFile(ctx context.Context, tenantID, registryID, normalizedName, filename, by string) (File, error)

	// RestoreRelease brings a removed release back with the files its
	// removal took (files removed on their own stay removed), clears its
	// removal tombstone and bumps the revision. A release removed at or
	// before notBefore is ErrRetentionEnded (see registries.RestoreCutoff), a
	// purged one ErrPurged, an active one ErrNotRemoved, one that does not
	// exist ErrNotFound. It returns the release and how many files returned.
	RestoreRelease(ctx context.Context, tenantID, registryID, normalizedName, version string, notBefore time.Time) (Release, int, error)

	// RestoreFile brings a file removed on its own back to ready, with the
	// same errors as RestoreRelease; ErrReleaseNotActive when its release is
	// removed (restore the release), ErrSdistExists when another source
	// distribution took the release's place.
	RestoreFile(ctx context.Context, tenantID, registryID, normalizedName, filename string, notBefore time.Time) (File, error)

	// PurgeRelease marks a removed release and its removed files purged and
	// upgrades the release's tombstone to purged, in one transaction, then
	// calls deleteBlobs with the keys of those files' content (file,
	// metadata and provenance objects) that no other live file row
	// references. The delete runs under a registry-wide lock that uploads
	// also take, so an upload cannot claim a blob that is being deleted.
	// Repeating the call for a purged release repeats the delete, so a
	// failed one can be retried. ErrNotRemoved for an active release,
	// ErrNotFound if it does not exist. It returns the release and the number
	// of its files.
	PurgeRelease(ctx context.Context, tenantID, registryID, normalizedName, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Release, int, error)

	// PurgePackage purges every removed release of the project as
	// PurgeRelease does. ErrNotRemoved if any release is still active,
	// ErrNotFound if there is none to purge.
	PurgePackage(ctx context.Context, tenantID, registryID, normalizedName, by string, deleteBlobs func(ctx context.Context, keys []string) error) ([]Release, int, error)

	// PurgeFile purges one removed file (the file of a removed release or
	// one removed on its own), with PurgeRelease's blob handling. Repeating
	// it for a purged file repeats the delete. ErrNotRemoved for a file that
	// is ready or pending, ErrNotFound if it does not exist.
	PurgeFile(ctx context.Context, tenantID, registryID, normalizedName, filename, by string, deleteBlobs func(ctx context.Context, keys []string) error) (File, error)

	// ListStalePending returns up to limit pending file claims older than
	// cutoff.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)

	// ReapPending deletes a pending claim that is still pending and older
	// than cutoff, with its release and project rows if nothing else is left
	// in them, and calls deleteBlobs with the keys of the claim's content that
	// no other file row references. Both happen under the same lock as an
	// upload's claim, so a finishing upload either finds its claim gone
	// (ErrClaimLost) or keeps its content. It reports false, without calling
	// deleteBlobs, when the claim is gone or no longer stale. If deleteBlobs
	// fails the claim stays.
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (reaped bool, err error)

	// AllVersionsPurged reports whether nothing of the project is left in
	// any hosted PyPI registry of the tenant but purged content.
	AllVersionsPurged(ctx context.Context, tenantID, normalizedName string) (bool, error)

	// FindHostedName returns a project whose normalized name matches one of
	// globs ("*" is any run of characters) in a hosted registry of the
	// tenant's organisation other than excludeRegistryID, which may be
	// another tenant's. A project with nothing but purged files no longer
	// holds its name. It backs the rule that a reservation cannot cover a
	// name another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every row of the registry, for a purged
	// registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}

// NewPurgeHook is the hook that deletes the rows of a purged PyPI registry;
// register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.PyPI, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}
