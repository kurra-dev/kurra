// Package gomodpackage is a tenant's own published Go modules: unlike
// internal/registry/gomod's mirror of proxy.golang.org, kurra is the
// origin for whatever a tenant uploads here. GOPROXY is read-only by
// spec (modules are normally published by pushing to version control),
// so uploads go through an admin API endpoint instead.
// internal/api/gomod.go checks a package here before falling through to
// the mirror on every read route, so a tenant's own module path shadows
// (or simply never collides with) a public one.
//
// Keyed by the module path in its GOPROXY wire-escaped form
// (golang.org/x/mod/module.EscapePath) — see Package's doc — and
// nothing about an uploaded version ever mutates afterward: there are no
// dist-tags and no yank. See docs/go/README.md.
package gomodpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested module or
// version doesn't exist.
var ErrNotFound = errors.New("gomodpackage: not found")

// ErrVersionExists is returned by PutVersion when this exact (module,
// version) is already uploaded — immutable once published, matching
// Go's own stronger-than-npm guarantee: a specific version's content can
// never change once it exists.
var ErrVersionExists = errors.New("gomodpackage: version already published")

// Package is one tenant's published Go module.
type Package struct {
	ID            string
	TenantID      string
	EscapedModule string // GOPROXY wire-escaped form — see the package doc
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Version is one uploaded version of a Package.
type Version struct {
	ID string
	// Version is the semantic version string, e.g. "v1.2.3".
	Version string
	// GoModContent is the go.mod file's raw text, extracted from inside
	// the uploaded zip at upload time — served directly for the .mod
	// route without re-opening the zip on every read.
	GoModContent  string
	ContentDigest string // sha256 of the .zip; also its blob storage key
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published Go modules.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published
	// module with this escaped path.
	GetPackage(ctx context.Context, tenantID, escapedModule string) (Package, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist. Used to build @v/list and to resolve @latest (see
	// gomodhosted's semver-aware selection).
	ListVersions(ctx context.Context, tenantID, escapedModule string) ([]Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, escapedModule, version string) (Version, error)

	// PutVersion creates the package row if this is its first version,
	// and inserts v. Returns ErrVersionExists if (escapedModule,
	// v.Version) is already uploaded, without calling store.
	//
	// The inserted row is the upload's claim on the whole version:
	// .info and .mod are served from the row
	// itself and store writes the .zip after the insert and before
	// commit, so a concurrent upload of the same version waits on the
	// claim and then gets ErrVersionExists. If store fails, nothing is
	// committed; store must clean up its own partial write before
	// returning, while the claim is still held.
	PutVersion(ctx context.Context, tenantID, escapedModule string, v Version, store func(ctx context.Context) error) (Package, Version, error)
}
