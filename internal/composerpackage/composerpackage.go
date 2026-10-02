// Package composerpackage is the Composer packages published to a hosted
// Composer registry. kurra is the origin for these: there is no upstream to
// defer to. Every package and version belongs to one registry
// (internal/registries) of one tenant, so the same vendor/name in two hosted
// registries is two independent packages. See docs/composer/README.md.
//
// Packages are keyed by (registry, vendor, name), the two halves of
// Composer's own "vendor/name", and nothing about a ready version ever
// mutates afterward.
package composerpackage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested package or
// version doesn't exist (or isn't ready).
var ErrNotFound = errors.New("composerpackage: not found")

// ErrVersionExists is returned by PublishVersion when this version, or
// another spelling of it (1.0.0 and v1.0.0 are one version), is already
// published. Versions are immutable once published, so the content behind a
// pinned composer.lock entry can never change.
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
	key, err = tombstones.CanonicalVersion(registries.Composer, version)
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
	return registries.NewPurgeHook(registries.Composer, func(ctx context.Context, r registries.Registry) error {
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
	Vendor    string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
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

	// ListVersions returns the package and its ready versions, oldest first,
	// and ErrNotFound if the package has no row or no ready version.
	ListVersions(ctx context.Context, tenantID, registryID, vendor, name string) (Package, []Version, error)

	// GetVersion returns the ready version spelled exactly version, and
	// ErrNotFound for any other state or a version that doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, vendor, name, version string) (Version, error)

	// PublishVersion creates the package row if this is its first version,
	// and publishes v in three steps. It returns ErrVersionExists if the
	// version (or another spelling of it) is published, ErrVersionPending if
	// another upload holds its claim, and ErrVersionRemoved if it was removed
	// or purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent upload of the same version is refused at
	// once. Then, outside any transaction, store writes the zip. Then a
	// second short transaction turns the row ready. If store fails the claim
	// is deleted (store must clean up its own partial write). A crash leaves
	// a pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, vendor, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// DeleteRegistryRows deletes every package and version row of the
	// registry, for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
