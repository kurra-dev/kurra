// Package composerpackage is a tenant's own published Composer
// packages, scoped to one specific internal/composerupstream.Upstream
// row (the one with Kind=="published" — see that field's doc). kurra is
// unconditionally the origin for a "published" row, so there's nothing
// to fall through to and no ambiguity about which upstream a package
// belongs to (it's always the one the admin route was called against).
// See internal/api/composer.go's ServePath dispatch and
// docs/composer/README.md.
//
// Keyed by (upstream_id, vendor, name) rather than a single "vendor/name"
// string — see Package's doc — and nothing about an uploaded version
// ever mutates afterward.
package composerpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist.
var ErrNotFound = errors.New("composerpackage: not found")

// ErrVersionExists is returned by PutVersion when this exact (package,
// version) is already uploaded — immutable once published.
var ErrVersionExists = errors.New("composerpackage: version already published")

// Package is one tenant's published Composer package, scoped to one
// upstream row.
type Package struct {
	ID         string
	TenantID   string
	UpstreamID string
	// Vendor and Name are Composer's own two-segment package-name
	// convention ("vendor/name") split into fields rather than kept as
	// one string — every caller already has them separately (parsed out
	// of a p2/{vendor}/{package}.json path, or out of the uploaded
	// composer.json's own "name" field), so there's no round trip
	// through concatenation-then-reparsing anywhere.
	Vendor    string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one uploaded version of a Package.
type Version struct {
	ID string
	// Version is the Composer version string, e.g. "1.2.3" or
	// "dev-main".
	Version string
	// ComposerJSON is the uploaded package's own composer.json, parsed
	// at upload time — composerhosted.Handler.ServePath merges in
	// "version"/"dist"/"time" and serves this directly for the
	// p2/{vendor}/{package}.json route without re-opening the zip on
	// every read, same "extract once at upload" convention as Go
	// modules' GoModContent.
	ComposerJSON  map[string]any
	ContentDigest string // sha256 of the .zip; also its blob storage key
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published Composer packages.
type Store interface {
	// GetPackage returns ErrNotFound if there's no published package by
	// this (tenantID, upstreamID, vendor, name).
	GetPackage(ctx context.Context, tenantID, upstreamID, vendor, name string) (Package, error)

	// HostedNames reports which of names ("vendor/name", matched
	// case-insensitively) tenantID has a package row for in any upstream.
	// Keys are the names as given.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist. Used to build a p2/{vendor}/{package}.json document.
	ListVersions(ctx context.Context, tenantID, upstreamID, vendor, name string) ([]Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, upstreamID, vendor, name, version string) (Version, error)

	// PutVersion creates the package row if this is its first version,
	// and inserts v. Returns ErrVersionExists if (vendor, name,
	// v.Version) is already uploaded for this upstream, without calling
	// store.
	//
	// The inserted row is the upload's claim:
	// store writes the zip after the insert
	// and before commit, so a concurrent upload of the same version waits
	// on the claim and then gets ErrVersionExists. If store fails, nothing
	// is committed; store must clean up its own partial write before
	// returning, while the claim is still held.
	PutVersion(ctx context.Context, tenantID, upstreamID, vendor, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)
}
