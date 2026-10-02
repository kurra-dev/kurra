// Package cargopackage is a tenant's own published Cargo crates: unlike
// internal/registry/cargo's mirror of index.crates.io, kurra is the
// origin for whatever a tenant `cargo publish`es here — there's no
// upstream to defer to. internal/api/cargo.go checks a package here
// before falling through to the mirror on the sparse-index and download
// routes, so a tenant's own crate name shadows (or simply never
// collides with) a public one.
//
// Shaped like internal/npmpackage (one tarball per version), plus one
// mutable per-version field real crates.io's own protocol has no npm
// equivalent for: Yanked (cargo yank/unyank). See docs/cargo/README.md.
package cargopackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package
// or version doesn't exist.
var ErrNotFound = errors.New("cargopackage: not found")

// ErrVersionExists is returned by PublishVersion when this exact
// (name, version) is already published — Cargo crates are immutable
// per-version once published, matching real crates.io's own "cannot
// publish over an existing version" behavior. Only yank/unyank may
// change anything about an already-published version afterward.
var ErrVersionExists = errors.New("cargopackage: version already published")

// Package is one tenant's published Cargo crate.
type Package struct {
	ID        string
	TenantID  string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID      string
	Version string
	// Metadata is the publish payload's own metadata JSON object
	// (deps/features/links/rust_version/...) verbatim — kept so the
	// sparse-index line can be regenerated from it on every read (see
	// cargoIndexLine in internal/cargohosted). Never trusted for
	// ContentDigest, which is always server-derived from the actual
	// uploaded .crate bytes.
	Metadata      map[string]any
	ContentDigest string // sha256 of the .crate; also the index line's "cksum" and the blob storage key
	SizeBytes     int64
	Yanked        bool
	CreatedAt     time.Time
}

// Store persists a tenant's published Cargo crates.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published crate
	// named name.
	GetPackage(ctx context.Context, tenantID, name string) (Package, error)

	// PublishVersion creates the package row if this is its first
	// version, and inserts v. Returns ErrVersionExists if (name,
	// v.Version) is already published, without calling store.
	//
	// The inserted row is the publish's claim:
	// store writes the .crate after the
	// insert and before commit, so a concurrent publish of the same
	// version waits on the claim and then gets ErrVersionExists. If store
	// fails, nothing is committed; store must clean up its own partial
	// write before returning, while the claim is still held.
	PublishVersion(ctx context.Context, tenantID, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, name, version string) (Version, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist. Ordered oldest-first — used to build the sparse-index
	// document, one line per version in publish order.
	ListVersions(ctx context.Context, tenantID, name string) ([]Version, error)

	// SetYanked flips version's yanked flag (cargo yank/unyank — the one
	// mutation real crates.io allows on an already-published version).
	// Returns ErrNotFound if the version doesn't exist.
	SetYanked(ctx context.Context, tenantID, name, version string, yanked bool) (Version, error)
}
