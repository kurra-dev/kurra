// Package npmpackage is the npm packages published to a hosted npm registry.
// kurra is the origin for these: there is no upstream to defer to. Every
// package and version belongs to one registry (internal/registries) of one
// tenant, so the same package name in two hosted registries is two
// independent packages. See docs/npm/README.md.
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

// Version states. Versions are published as ready; pending and removed are
// reserved for staged publishes and soft removal.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
)

// Package is one published npm package of a registry — the unversioned half
// (name + dist-tags); Version holds everything per-version.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	Name       string
	DistTags   map[string]string // e.g. {"latest": "1.2.0", "next": "2.0.0-beta.1"}
	// Rev counts the writes to the package and its versions: 1 when the
	// package is created, plus one for every later write.
	Rev       int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID      string
	Version string
	// VersionKey is the canonical form of Version (tombstones.CanonicalVersion):
	// two spellings of one version, such as "1.0.0" and "v1.0.0", share it,
	// and a package holds at most one version per key.
	VersionKey string
	// Manifest is the version's manifest object as the publish payload
	// sent it, minus "dist" — dist is always derived server-side from the
	// actual stored tarball bytes (ContentDigest/Shasum/Integrity below),
	// never trusted from the client: a manifest GET can't be made to
	// point npm install at bytes kurra never verified.
	Manifest map[string]any
	// ContentDigest is the tarball's sha256.
	ContentDigest string
	Shasum        string // sha1 hex — npm's legacy dist.shasum
	Integrity     string // sha512 SRI ("sha512-...") — npm's dist.integrity
	SizeBytes     int64
	Deprecated    string // deprecation message; "" = not deprecated
	// PublishedBy is the user id of the publishing principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
}

// Store persists the npm packages of hosted registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant
// finds nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no package named
	// name.
	GetPackage(ctx context.Context, tenantID, registryID, name string) (Package, error)

	// HostedNames reports which of names the tenant has a package row for in
	// any of its hosted registries.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)

	// PublishVersion creates the package row if this is its first
	// version, and inserts v. Returns ErrVersionExists if
	// (name, v.Version) or another spelling of the same version is already
	// published, without calling store.
	//
	// The inserted row is the publish's claim:
	// store writes the tarball after the
	// insert and before commit, so a concurrent publish of the same
	// version waits on the claim and then gets ErrVersionExists. If store
	// fails, nothing is committed; store must clean up its own partial
	// write before returning, while the claim is still held.
	PublishVersion(ctx context.Context, tenantID, registryID, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, name, version string) (Version, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist (as opposed to existing with zero versions, which can't
	// happen — see UnpublishVersion).
	ListVersions(ctx context.Context, tenantID, registryID, name string) ([]Version, error)

	// SetDeprecated sets (message != "") or clears (message == "")
	// version's deprecation message.
	SetDeprecated(ctx context.Context, tenantID, registryID, name, version, message string) error

	// SetDistTag points tag at version, creating tag if it's new.
	// Returns ErrNotFound if version isn't an already-published version
	// of name.
	SetDistTag(ctx context.Context, tenantID, registryID, name, tag, version string) (Package, error)

	// DeleteDistTag removes tag. Returns ErrNotFound if tag doesn't
	// exist.
	DeleteDistTag(ctx context.Context, tenantID, registryID, name, tag string) (Package, error)

	// UnpublishVersion removes one version. If it was the package's last
	// remaining version, the package row is removed too — matching real
	// npm's own "unpublishing the last version unpublishes the package"
	// behavior. Returns ErrNotFound if the version doesn't exist.
	UnpublishVersion(ctx context.Context, tenantID, registryID, name, version string) error

	// UnpublishPackage removes every version and the package row itself
	// — npm unpublish with no version given. Returns ErrNotFound if the
	// package doesn't exist.
	UnpublishPackage(ctx context.Context, tenantID, registryID, name string) error
}
