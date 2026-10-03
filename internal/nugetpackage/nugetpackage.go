// Package nugetpackage is a tenant's own pushed NuGet packages: unlike
// internal/registry/nuget's mirror of api.nuget.org, kurra is the origin
// for whatever a tenant `nuget push`es here — there's no upstream to
// defer to. internal/api/nuget.go checks a package here before falling
// through to the mirror on both GET and PUT/DELETE, so a tenant's own
// package id shadows (or simply never collides with) a public one.
//
// One immutable .nupkg per version, no multi-file split — see
// docs/nuget/README.md.
package nugetpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package
// or version doesn't exist.
var ErrNotFound = errors.New("nugetpackage: not found")

// ErrVersionExists is returned by PublishVersion when this exact
// (id, version) is already pushed — NuGet packages are immutable
// per-version once pushed, matching api.nuget.org's own "cannot push
// over an existing version" behavior.
var ErrVersionExists = errors.New("nugetpackage: version already pushed")

// Package is one tenant's pushed NuGet package. ID is always lowercase
// — NuGet's own flat-container convention, and the only case kurra's
// mirror route ever looks packages up by.
type Package struct {
	ID        string
	TenantID  string
	PackageID string // lowercase NuGet package id
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one pushed version of a Package.
type Version struct {
	ID      string
	Version string
	// Nuspec is the package's .nuspec, parsed into a JSON-friendly map
	// (id/version/authors/description/dependencies/...) — kept so a
	// re-served .nuspec file doesn't need to re-open the stored .nupkg
	// zip on every read. Always parsed from the uploaded .nupkg itself,
	// never trusted as a separately-supplied value.
	Nuspec        map[string]any
	ContentDigest string // sha512 of the .nupkg; also its blob storage key — NuGet's own hash algorithm convention
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's pushed NuGet packages.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no pushed package
	// with this id.
	GetPackage(ctx context.Context, tenantID, id string) (Package, error)

	// PublishVersion creates the package row if this is its first
	// version, and inserts v. Returns ErrVersionExists if (id,
	// v.Version) is already pushed, without calling store.
	//
	// The inserted row is the push's claim:
	// store writes the .nupkg after the
	// insert and before commit, so a concurrent push of the same version
	// waits on the claim and then gets ErrVersionExists. If store fails,
	// nothing is committed; store must clean up its own partial write
	// before returning, while the claim is still held.
	PublishVersion(ctx context.Context, tenantID, id string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, id, version string) (Version, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist.
	ListVersions(ctx context.Context, tenantID, id string) ([]Version, error)

	// DeleteVersion removes one version. If it was the package's last
	// remaining version, the package row is removed too. Returns
	// ErrNotFound if the version doesn't exist. This is a full removal,
	// not a NuGet.org-style unlist.
	DeleteVersion(ctx context.Context, tenantID, id, version string) error
}
