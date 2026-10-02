// Package npmpackage is a tenant's own published npm packages: unlike
// internal/registry/npm's mirror of registry.npmjs.org, kurra is the
// origin for whatever a tenant `npm publish`es here — there's no upstream
// to defer to. internal/api/npm.go checks a package here before falling
// through to the mirror on both GET and PUT, so a tenant's own package
// name shadows (or simply never collides with) a public one.
//
// Unlike internal/helmregistry's virtual Helm registries, there's no
// per-tenant admin-created "registry" resource or hostname here: npm's
// protocol has no per-request hostname-addressing constraint the way
// docker/helm pulls do (see internal/upstream's package doc), so a
// tenant's published packages just live under their tenant ID directly,
// reachable on the same shared /npm/ route every mirror request already
// uses. See docs/npm/README.md.
package npmpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist.
var ErrNotFound = errors.New("npmpackage: not found")

// ErrVersionExists is returned by PublishVersion when this exact
// (name, version) is already published — npm packages are immutable
// per-version once published; a client must unpublish first (or bump the
// version), matching registry.npmjs.org's own "cannot publish over a
// previously published version" behavior.
var ErrVersionExists = errors.New("npmpackage: version already published")

// Package is one tenant's published npm package — the unversioned half
// (name + dist-tags); Version holds everything per-version.
type Package struct {
	ID        string
	TenantID  string
	Name      string
	DistTags  map[string]string // e.g. {"latest": "1.2.0", "next": "2.0.0-beta.1"}
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID      string
	Version string
	// Manifest is the version's manifest object as the publish payload
	// sent it, minus "dist" — dist is always derived server-side from the
	// actual stored tarball bytes (ContentDigest/Shasum/Integrity below),
	// never trusted from the client: a manifest GET can't be made to
	// point npm install at bytes kurra never verified. See
	// npmDistObject (internal/api/npm.go).
	Manifest map[string]any
	// ContentDigest is the tarball's sha256 — also its storage key
	// (cache.Gateway.PutDirect/GetDirect with Ecosystem "npm-published").
	ContentDigest string
	Shasum        string // sha1 hex — npm's legacy dist.shasum
	Integrity     string // sha512 SRI ("sha512-...") — npm's dist.integrity
	SizeBytes     int64
	Deprecated    string // deprecation message; "" = not deprecated
	CreatedAt     time.Time
}

// Store persists a tenant's published npm packages.
type Store interface {
	// GetPackage returns ErrNotFound if tenantID has no published package
	// named name.
	GetPackage(ctx context.Context, tenantID, name string) (Package, error)

	// HostedNames reports which of names tenantID has a package row for.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)

	// PublishVersion creates the package row if this is its first
	// version, and inserts v. Returns ErrVersionExists if
	// (name, v.Version) is already published, without calling store.
	//
	// The inserted row is the publish's claim:
	// store writes the tarball after the
	// insert and before commit, so a concurrent publish of the same
	// version waits on the claim and then gets ErrVersionExists. If store
	// fails, nothing is committed; store must clean up its own partial
	// write before returning, while the claim is still held.
	PublishVersion(ctx context.Context, tenantID, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, name, version string) (Version, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist (as opposed to existing with zero versions, which can't
	// happen — see UnpublishVersion).
	ListVersions(ctx context.Context, tenantID, name string) ([]Version, error)

	// SetDeprecated sets (message != "") or clears (message == "")
	// version's deprecation message.
	SetDeprecated(ctx context.Context, tenantID, name, version, message string) error

	// SetDistTag points tag at version, creating tag if it's new.
	// Returns ErrNotFound if version isn't an already-published version
	// of name.
	SetDistTag(ctx context.Context, tenantID, name, tag, version string) (Package, error)

	// DeleteDistTag removes tag. Returns ErrNotFound if tag doesn't
	// exist.
	DeleteDistTag(ctx context.Context, tenantID, name, tag string) (Package, error)

	// UnpublishVersion removes one version. If it was the package's last
	// remaining version, the package row is removed too — matching real
	// npm's own "unpublishing the last version unpublishes the package"
	// behavior. Returns ErrNotFound if the version doesn't exist.
	UnpublishVersion(ctx context.Context, tenantID, name, version string) error

	// UnpublishPackage removes every version and the package row itself
	// — npm unpublish with no version given. Returns ErrNotFound if the
	// package doesn't exist.
	UnpublishPackage(ctx context.Context, tenantID, name string) error
}
