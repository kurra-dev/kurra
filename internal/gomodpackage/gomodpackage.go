// Package gomodpackage is the Go modules uploaded to a hosted Go registry.
// kurra is the origin for these: there is no upstream to defer to. Every
// module and version belongs to one registry (internal/registries) of one
// tenant, so the same module path in two hosted registries is two independent
// modules. GOPROXY is read-only by spec (modules are normally published by
// pushing to version control), so uploads go through an admin API endpoint.
// See docs/go/README.md.
//
// Modules are keyed by their path in the GOPROXY wire-escaped form
// (golang.org/x/mod/module.EscapePath), and nothing about a ready version ever
// mutates afterward: there are no dist-tags.
package gomodpackage

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested module or
// version doesn't exist (or isn't ready).
var ErrNotFound = errors.New("gomodpackage: not found")

// ErrVersionExists is returned by PublishVersion when this version is already
// uploaded: versions are immutable once published, so the content behind a
// pinned go.sum line can never change.
var ErrVersionExists = errors.New("gomodpackage: version already published")

// ErrVersionPending is returned by PublishVersion when another upload of the
// same version holds the claim and has not finished.
var ErrVersionPending = errors.New("gomodpackage: another upload of this version is in progress")

// ErrVersionRemoved is returned by PublishVersion when the version was removed
// (or purged) earlier: go.sum files may already pin it, so the same module
// and version is never uploaded again.
var ErrVersionRemoved = errors.New("gomodpackage: version was removed and cannot be published again")

// ErrClaimLost is returned by PublishVersion when the upload's pending claim
// disappeared before the upload finished. Nothing was published.
var ErrClaimLost = errors.New("gomodpackage: the upload took too long and its claim expired")

// Version states. A version is pending while its upload is in flight (the row
// is the claim on the version), ready once published, removed after a soft
// removal and purged once its content is deleted. Readers see only ready
// versions.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// VersionKey returns the canonical key of a module version
// (tombstones.CanonicalVersion), the form a version is stored and compared
// under.
func VersionKey(version string) (string, error) {
	return tombstones.CanonicalVersion(registries.Go, version)
}

// BlobPrefix is where a registry's module zips live: content-addressed objects
// under the registry's storage prefix, so purging the registry deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "go/blobs/sha256/"
}

// BlobKey is the object key of a module zip with the given sha256 (hex). A key
// is never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the modules and versions of a purged
// Go registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(registries.Go, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Package is one module of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	// EscapedModule is the module path in its GOPROXY wire-escaped form.
	EscapedModule string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Version is one uploaded version of a Package.
type Version struct {
	ID string
	// Version is the canonical semantic version, e.g. "v1.2.3".
	Version string
	// VersionKey is the canonical form of Version (VersionKey): a module holds
	// at most one version per key.
	VersionKey string
	// GoModContent is the go.mod file's raw text, read from the uploaded zip
	// (or the one a zip without go.mod is served with), so the .mod route
	// does not open the zip on every read.
	GoModContent string
	// ContentDigest is the sha256 of the .zip and the key of its blob
	// (BlobKey), always computed from the uploaded bytes.
	ContentDigest string
	SizeBytes     int64
	// PublishedBy is the user id of the uploading principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	// PublishedAt is when the version became ready; zero until then.
	PublishedAt time.Time
	// CommitTime is the commit time the uploader recorded, nil if none.
	CommitTime *time.Time
}

// Time is the time the version's .info reports: the recorded commit time,
// else the time it was published.
func (v Version) Time() time.Time {
	if v.CommitTime != nil {
		return *v.CommitTime
	}
	return v.PublishedAt
}

// Store persists the modules of hosted Go registries. Every method is scoped
// to one registry of one tenant; a registry id of another tenant finds
// nothing.
type Store interface {
	// ListVersions returns the module and its ready versions, oldest first,
	// and ErrNotFound if the module has no row or no ready version. Pending
	// versions are not listed.
	ListVersions(ctx context.Context, tenantID, registryID, escapedModule string) (Package, []Version, error)

	// GetVersion returns the ready version, or ErrNotFound.
	GetVersion(ctx context.Context, tenantID, registryID, escapedModule, version string) (Version, error)

	// PublishVersion creates the module row if this is its first version, and
	// publishes v in three steps. It returns ErrVersionExists if the version
	// is published, ErrVersionPending if another upload holds its claim and
	// ErrVersionRemoved if it was removed or purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent upload of the same version is refused at
	// once. Then, outside any transaction, store writes the zip. Then a
	// second short transaction turns the row ready. If store fails the claim
	// is deleted (store must clean up its own partial write). A crash leaves
	// a pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, escapedModule string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// DeleteRegistryRows deletes every module and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
