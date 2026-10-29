// Package composerpackage is the Composer packages published to a hosted
// Composer registry. kurra is the origin for these: there is no upstream to
// defer to. Every package and version belongs to one registry
// (internal/registries) of one tenant, so the same vendor/name in two hosted
// registries is two independent packages. See docs/composer/README.md.
//
// Packages are keyed by (registry, vendor, name), the two halves of
// Composer's own "vendor/name". A release never changes once ready. A dev
// version is a branch, which moves: uploading it again supersedes the earlier
// upload, which stays downloadable by its reference for the registry's
// retention window so a lock that pins it keeps installing.
package composerpackage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist (or isn't ready).
var ErrNotFound = errors.New("composerpackage: not found")

// ErrVersionExists is returned by PublishVersion when this release, or
// another spelling of it (1.0.0 and v1.0.0 are one version), is already
// published. Releases are immutable once published, so the content behind a
// pinned composer.lock entry can never change. A dev version is not refused:
// it supersedes the earlier upload.
var ErrVersionExists = errors.New("composerpackage: version already published")

// ErrVersionPending is returned by PublishVersion when another upload of the
// same version holds the claim and has not finished.
var ErrVersionPending = errors.New("composerpackage: another upload of this version is in progress")

// ErrVersionRemoved is returned by PublishVersion when the version was
// removed (or purged) earlier: lock files may already pin it, so the same
// package and version is never published again.
var ErrVersionRemoved = errors.New("composerpackage: version was removed and cannot be published again")

// ErrClaimLost is returned by PublishVersion when the upload's pending claim
// disappeared before the upload finished. Nothing was published.
var ErrClaimLost = errors.New("composerpackage: the upload took too long and its claim expired")

// ErrNotRemoved is returned by a restore or purge of a version that is still
// published: only removed content can be restored or purged.
var ErrNotRemoved = errors.New("composerpackage: version is not removed")

// ErrPurged is returned by a restore of a purged version: its content is
// deleted.
var ErrPurged = errors.New("composerpackage: version was purged")

// ErrRetentionEnded is returned by a restore of a version removed longer ago
// than the registry's retention period.
var ErrRetentionEnded = errors.New("composerpackage: the retention period of the removed version has ended")

// Version states. A version is pending while its upload is in flight (the row
// is the claim on the version), ready once published, superseded once a newer
// upload of the same dev version replaced it, removed after a soft removal and
// purged once its content is deleted. Readers list only ready versions; a
// superseded upload is served only by its reference, until its retention
// window (counted from RemovedAt) ends.
const (
	StatePending    = "pending"
	StateReady      = "ready"
	StateSuperseded = "superseded"
	StateRemoved    = "removed"
	StatePurged     = "purged"
)

// MaxNameLen bounds a "vendor/name" package name.
const MaxNameLen = 255

// namePattern is the package name grammar of Composer's own schema: both
// halves lowercase, with single separators.
// https://getcomposer.org/doc/04-schema.md#name
var namePattern = regexp.MustCompile(`^[a-z0-9]([_.-]?[a-z0-9]+)*/[a-z0-9](([_.]?|-{0,2})[a-z0-9]+)*$`)

// ParseName splits a "vendor/name" package name and reports why it is not
// one Composer accepts.
func ParseName(name string) (vendor, pkg string, err error) {
	switch {
	case name == "":
		return "", "", errors.New("the package name is empty")
	case len(name) > MaxNameLen:
		return "", "", fmt.Errorf("the package name is longer than %d characters", MaxNameLen)
	case !namePattern.MatchString(name):
		return "", "", errors.New("the package name must be lowercase vendor/name, letters, digits and single '_', '.' or '-' separators")
	}
	vendor, pkg, _ = strings.Cut(name, "/")
	return vendor, pkg, nil
}

// versionPathPattern is the version spellings that are safe in the dist URL
// path: no dot-dot, no empty segment, no whitespace or URL syntax.
var versionPathPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~/-]*$`)

var (
	versionPattern   = regexp.MustCompile(`(?i)^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:\.(\d+))?(?:[._-]?(stable|beta|b|rc|alpha|a|patch|pl|p)(?:[.-]?(\d+))?)?(?:-dev)?$`)
	branchDevPattern = regexp.MustCompile(`(?i)^(\d+)\.x-dev$`)
)

// ParseVersion checks that version is a Composer version and returns its
// normalized form, the key a package holds at most one version under (so
// "1.0.0", "v1.0.0" and "1.0.0.0" are one version) and the version_normalized
// clients compare on. dev is true for a branch ("dev-main", "2.x-dev",
// "1.0.0-dev"); those are never tombstoned, as they move when re-published
// upstream, though a hosted registry holds each spelling once like any other
// version.
func ParseVersion(version string) (key string, dev bool, err error) {
	if len(version) > 128 || !versionPathPattern.MatchString(version) ||
		strings.Contains(version, "..") || strings.Contains(version, "//") || strings.HasSuffix(version, "/") {
		return "", false, fmt.Errorf("%q is not a valid Composer version", version)
	}
	key, err = tombstones.CanonicalVersion(ecosystem.Composer, version)
	switch {
	case err == nil:
		return key, false, nil
	case errors.Is(err, tombstones.ErrNotTombstonable):
		key, ok := normalizeDev(version)
		if !ok {
			return "", false, fmt.Errorf("%q is not a valid Composer version", version)
		}
		return key, true, nil
	}
	return "", false, fmt.Errorf("%q is not a valid Composer version", version)
}

// normalizeDev is version_normalized of a dev version: "dev-<branch>" as
// written, "N.x-dev" as N.9999999.9999999.9999999-dev, and a numeric version
// with a -dev suffix padded to four parts.
func normalizeDev(v string) (string, bool) {
	if strings.HasPrefix(strings.ToLower(v), "dev-") && len(v) > 4 {
		return v, true
	}
	if m := branchDevPattern.FindStringSubmatch(v); m != nil {
		return m[1] + ".9999999.9999999.9999999-dev", true
	}
	m := versionPattern.FindStringSubmatch(v)
	if m == nil || !strings.HasSuffix(strings.ToLower(v), "-dev") {
		return "", false
	}
	parts := []string{m[1], "0", "0", "0"}
	for i := 2; i <= 4; i++ {
		if m[i] != "" {
			parts[i-1] = m[i]
		}
	}
	out := strings.Join(parts, ".")
	switch strings.ToLower(m[5]) {
	case "alpha", "a":
		out += "-alpha" + m[6]
	case "beta", "b":
		out += "-beta" + m[6]
	case "rc":
		out += "-RC" + m[6]
	case "patch", "pl", "p":
		out += "-patch" + m[6]
	}
	return out + "-dev", true
}

// BlobPrefix is where a registry's package zips live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "composer/blobs/sha256/"
}

// BlobKey is the object key of a zip with the given sha256 (hex). A key is
// never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the packages and versions of a purged
// Composer registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Composer, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Package is one published Composer package of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	// Vendor and Name are the two halves of "vendor/name", split into fields
	// because callers parse them out of a p2/{vendor}/{package}.json path or
	// the uploaded composer.json's "name" and never need them joined.
	Vendor string
	Name   string
	// Revision increases with every change to what the package serves, so it
	// and the package id identify one rendering of its documents. A write that
	// changes what a read returns (a version becoming ready or being
	// superseded, the abandoned flag, a removal or restore) bumps it in the
	// same transaction and moves UpdatedAt forward by at least a second.
	Revision int64
	// Abandoned and Replacement are Composer's abandoned flag: every version
	// entry of the package carries it, naming Replacement when set.
	Abandoned   bool
	Replacement string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID string
	// Version is the Composer version string as published, e.g. "1.2.3" or
	// "dev-main".
	Version string
	// VersionKey is the normalized form of Version (ParseVersion): a package
	// holds at most one version per key, and it is the document's
	// version_normalized.
	VersionKey string
	// Dev is true for a branch version, served in the package's "~dev"
	// document rather than the stable one.
	Dev bool
	// ComposerJSON is the uploaded package's own composer.json, parsed at
	// upload time and served merged with kurra's own version, dist and time
	// fields, so a read never opens the zip.
	ComposerJSON map[string]any
	// ContentDigest is the sha256 of the zip; also the key of its blob
	// (BlobKey).
	ContentDigest string
	// ContentSHA1 is the sha1 of the zip, the dist "shasum" Composer checks a
	// download against.
	ContentSHA1 string
	SizeBytes   int64
	// PublishedBy is the user id of the uploading principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	// PublishedAt is when the version became ready (the time its entry
	// reports); zero until then.
	PublishedAt time.Time
	// Supersedes is set only on the version PublishVersion returns, when the
	// upload replaced an earlier upload of the same dev version: the sha256
	// of the replaced zip.
	Supersedes string
}

// ReferenceLen is the length of a Version's Reference.
const ReferenceLen = 40

// Reference is what identifies this upload of the version: the first 40 hex
// digits of the zip's sha256. It is the dist reference, so a lock records
// which upload of a moving branch it holds, and part of the download URL, so a
// superseded upload stays addressable.
func (v Version) Reference() string {
	return Reference(v.ContentDigest)
}

// Reference is the Reference of a zip with the given sha256 (hex).
func Reference(sha256Hex string) string {
	if len(sha256Hex) < ReferenceLen {
		return sha256Hex
	}
	return sha256Hex[:ReferenceLen]
}

// PendingClaim is a version row still pending, as the reaper lists it.
type PendingClaim struct {
	ID         string
	TenantID   string
	RegistryID string
	// Vendor and Name are the two halves of the package's "vendor/name".
	Vendor  string
	Name    string
	Version string
	// Digest is the sha256 of the zip the claim would have stored.
	Digest string
	Since  time.Time
}

// Store persists the packages of hosted Composer registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant finds
// nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no package
	// vendor/name.
	GetPackage(ctx context.Context, tenantID, registryID, vendor, name string) (Package, error)

	// HostedNames reports which of names ("vendor/name", matched
	// case-insensitively) tenantID has a package row for in any of its
	// registries. Keys are the names as given.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)

	// ListVersions returns the package and its ready versions, oldest first.
	// The list is empty, not an error, when every version was removed: the
	// name stays the registry's. ErrNotFound means the package has no row, or
	// only a pending upload that has not published anything yet.
	ListVersions(ctx context.Context, tenantID, registryID, vendor, name string) (Package, []Version, error)

	// GetVersion returns the ready version spelled exactly version, and
	// ErrNotFound for any other state or a version that doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, vendor, name, version string) (Version, error)

	// GetVersionByReference returns the upload of version whose Reference is
	// reference, if it is ready or superseded (the caller decides whether a
	// superseded upload is still inside its retention window). ErrNotFound
	// for any other state, spelling or reference.
	GetVersionByReference(ctx context.Context, tenantID, registryID, vendor, name, version, reference string) (Version, error)

	// ListNames returns the "vendor/name" of every package that has a row
	// other than a pending claim, in any state, sorted, and the latest time
	// any of them changed. A package whose versions were all removed is
	// listed: the registry still owns the name.
	ListNames(ctx context.Context, tenantID, registryID string) (names []string, modified time.Time, err error)

	// Generation returns the registry's generation: every write that changes
	// what ListNames returns moves it forward in its own transaction, so a
	// document built after reading it is at least that current.
	Generation(ctx context.Context, tenantID, registryID string) (string, error)

	// SetAbandoned sets or clears the package's abandoned flag and the
	// replacement it names. It reports whether anything changed; setting the
	// flag it already has changes nothing and does not bump the revision.
	// ErrNotFound if the package has no row.
	SetAbandoned(ctx context.Context, tenantID, registryID, vendor, name string, abandoned bool, replacement string) (pkg Package, changed bool, err error)

	// PublishVersion creates the package row if this is its first version,
	// and publishes v in three steps. It returns ErrVersionExists if the
	// release (or another spelling of it) is published, ErrVersionPending if
	// another upload holds its claim, and ErrVersionRemoved if it was removed
	// or purged, without calling store. A dev version is never refused for
	// existing: the ready upload of the same dev version becomes superseded
	// when this one turns ready, and the returned version's Supersedes names
	// it.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent upload of the same version is refused at
	// once. Then, outside any transaction, store writes the zip. Then a
	// second short transaction turns the row ready, supersedes the earlier dev
	// upload and bumps the package revision. If store fails the claim is
	// deleted (store must clean up its own partial write). A crash leaves a
	// pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, vendor, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// RemoveVersion soft-removes the ready version, given in any spelling of
	// it. The row turns removed and, for a release, a permanent removed
	// tombstone is written on the package name and canonical version in the
	// same transaction. A dev version is a branch and is never tombstoned,
	// but the earlier uploads it superseded are removed with it, so none of
	// them stays downloadable by its reference. The zips are kept. ErrNotFound
	// if the package or a ready version does not exist, which includes one
	// removed already.
	RemoveVersion(ctx context.Context, tenantID, registryID, vendor, name, version, by, reason string) (Package, Version, error)

	// RemovePackage removes every ready version of the package as
	// RemoveVersion does each. The package row stays, so the name remains the
	// registry's and its p2 document is an empty list. ErrNotFound if the
	// package has no ready version.
	RemovePackage(ctx context.Context, tenantID, registryID, vendor, name, by, reason string) (Package, []Version, error)

	// RestoreVersion returns a removed version to ready and clears a release's
	// removed tombstone. The version must have been removed after notBefore
	// (registries.RestoreCutoff): ErrRetentionEnded otherwise, ErrPurged for a
	// purged version and ErrNotRemoved for one that is not removed. Restoring
	// a dev version brings back its newest removed upload, and the earlier
	// uploads removed with it turn superseded again with a fresh retention
	// window; it is refused with ErrVersionExists, or ErrVersionPending, when
	// the version was uploaded again after the removal.
	RestoreVersion(ctx context.Context, tenantID, registryID, vendor, name, version string, notBefore time.Time) (Package, Version, error)

	// PurgeVersion marks the removed version (every removed upload of it, for
	// a dev version) purged, keeps a permanent purged tombstone for a release
	// and has deleteBlobs delete the content (object keys within the
	// registry's prefix) no other version row still references. PurgePackage
	// does it for every removed version of the package and refuses
	// (ErrNotRemoved) while one is still published. Purging purged content
	// repeats the delete, so a purge whose delete failed can be called again.
	// The delete runs under a lock an upload's claim also takes, so an upload
	// cannot claim content that is being deleted. ErrNotRemoved for a
	// published version, ErrNotFound if there is none.
	PurgeVersion(ctx context.Context, tenantID, registryID, vendor, name, version, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, Version, error)
	PurgePackage(ctx context.Context, tenantID, registryID, vendor, name, by string, deleteBlobs func(ctx context.Context, keys []string) error) (Package, []Version, error)

	// ListStalePending returns the pending claims older than cutoff, oldest
	// first. ReapPending deletes one of them, and its package row when nothing
	// else is left in it, plus the content no other version references; it
	// reports false when the claim was no longer pending or stale. It never
	// touches a ready, superseded, removed or purged row.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]PendingClaim, error)
	ReapPending(ctx context.Context, claim PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)

	// AllVersionsPurged reports whether every version of the package name, in
	// every hosted Composer registry of the tenant, is purged (true also when
	// there is none).
	AllVersionsPurged(ctx context.Context, tenantID, name string) (bool, error)

	// FindHostedName returns a package whose vendor matches one of globs ("*"
	// is any run of characters) in a hosted registry of the tenant's
	// organisation other than excludeRegistryID, which may be another
	// tenant's. A Composer reservation is a vendor, so the globs are matched
	// against the vendor, not the whole name. A package with nothing but purged
	// versions no longer holds its name. It backs the rule that a reservation
	// cannot cover a package another hosted registry already holds.
	// The scope bounds which tenants are searched (see reservations.NameScope).
	FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error)

	// DeleteRegistryRows deletes every package and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
