// Package npmpackage is the npm packages published to a hosted npm registry.
// kurra is the origin for these: there is no upstream to defer to. Every
// package and version belongs to one registry (internal/registries) of one
// tenant, so the same package name in two hosted registries is two
// independent packages. See docs/npm/README.md.
package npmpackage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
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

// ErrRevConflict is returned by a write that carries the revision the client
// last read when the package has changed since. Nothing was written.
var ErrRevConflict = errors.New("npmpackage: package changed since the given revision")

// ErrInvalidDistTag is returned when a write would point a dist-tag at a
// version the package does not have. Nothing was written.
var ErrInvalidDistTag = errors.New("npmpackage: dist-tag points at a version that is not published")

// RevString is the "_rev" clients see for pkg: the stored revision, a dash
// and a digest of the package id and revision, the shape npm registries have
// always used. Only the number is meaningful; ParseRev reads it back.
func RevString(pkg Package) string {
	sum := sha256.Sum256([]byte(pkg.ID + ":" + strconv.FormatInt(pkg.Rev, 10)))
	return strconv.FormatInt(pkg.Rev, 10) + "-" + hex.EncodeToString(sum[:16])
}

// ParseRev returns the revision number of a "_rev" string. ok is false when
// s does not start with a positive number followed by a dash.
func ParseRev(s string) (rev int64, ok bool) {
	num, _, found := strings.Cut(s, "-")
	if !found {
		return 0, false
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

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
	//
	// distTags are merged into the package's dist-tags in the same
	// transaction; a tag pointing at a version that is neither v nor
	// already published fails the whole publish with ErrInvalidDistTag.
	// The package's revision is bumped once (a new package starts at 1).
	// Publishing carries no revision, so it never conflicts on one.
	PublishVersion(ctx context.Context, tenantID, registryID, name string, v Version, distTags map[string]string, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns ErrNotFound if the version doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, name, version string) (Version, error)

	// ListVersions returns ErrNotFound if the package itself doesn't
	// exist (as opposed to existing with zero versions, which can't
	// happen — see UnpublishVersion).
	ListVersions(ctx context.Context, tenantID, registryID, name string) ([]Version, error)

	// SetDeprecations sets (message != "") or clears (message == "") the
	// deprecation message of each version in messages, in one write that
	// bumps the revision. It is a compare-and-swap: rev must be the
	// package's current revision or nothing is written and the error is
	// ErrRevConflict. A version that is not published is ErrNotFound.
	SetDeprecations(ctx context.Context, tenantID, registryID, name string, rev int64, messages map[string]string) (Package, error)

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
	//
	// It is a compare-and-swap on rev (ErrRevConflict, nothing written).
	// distTags, when non-nil, replace the package's dist-tags in the same
	// write and must each point at a version that remains
	// (ErrInvalidDistTag, nothing written); nil only drops the tags that
	// pointed at the removed version. The returned package is the one after
	// the write; for a removed package it is the last state seen.
	UnpublishVersion(ctx context.Context, tenantID, registryID, name, version string, rev int64, distTags map[string]string) (Package, error)

	// UnpublishPackage removes every version and the package row itself
	// — npm unpublish with no version given. Returns ErrNotFound if the
	// package doesn't exist, and ErrRevConflict (nothing written) if rev is
	// not the package's current revision.
	UnpublishPackage(ctx context.Context, tenantID, registryID, name string, rev int64) error
}
