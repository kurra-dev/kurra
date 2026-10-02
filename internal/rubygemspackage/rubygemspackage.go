// Package rubygemspackage is the gems pushed to a hosted RubyGems registry.
// kurra is the origin for these: there is no upstream to defer to. Every gem
// and version belongs to one registry (internal/registries) of one tenant, so
// the same gem name in two hosted registries is two independent gems. See
// docs/rubygems/README.md.
package rubygemspackage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested gem or version
// doesn't exist (or isn't ready).
var ErrNotFound = errors.New("rubygemspackage: not found")

// ErrVersionExists is returned by PublishVersion when this version for this
// platform, or another spelling of it (1.0 and 1.0.0 are one version), is
// already pushed. Versions are immutable once pushed, as on rubygems.org; only
// removal changes anything afterwards.
var ErrVersionExists = errors.New("rubygemspackage: version already published")

// ErrVersionPending is returned by PublishVersion when another push of the
// same version holds the claim and has not finished.
var ErrVersionPending = errors.New("rubygemspackage: another push of this version is in progress")

// ErrVersionRemoved is returned by PublishVersion when the version was removed
// (or purged) earlier: lockfiles may already pin it, so the same name,
// version and platform is never pushed again.
var ErrVersionRemoved = errors.New("rubygemspackage: version was removed and cannot be published again")

// ErrClaimLost is returned by PublishVersion when the push's pending claim
// disappeared before the push finished. Nothing was published.
var ErrClaimLost = errors.New("rubygemspackage: the push took too long and its claim expired")

// ErrNameTaken is returned by PublishVersion when the registry already has a
// gem whose name differs from name only in letter case. rubygems.org refuses
// such a name, and a lookup by one spelling would otherwise find the other.
var ErrNameTaken = errors.New("rubygemspackage: a gem with this name in another letter case exists")

// ErrRemoved is returned by RemoveVersion when the version was removed (or
// purged) already. rubygems.org answers a second yank of a version the same
// way.
var ErrRemoved = errors.New("rubygemspackage: version already removed")

// Version states. A version is pending while its push is in flight (the row is
// the claim on the version), ready once published, removed after a soft
// removal and purged once its content is deleted. Downloads and the compact
// index serve only ready versions.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// RubyPlatform is the platform of a pure-ruby gem.
const RubyPlatform = "ruby"

// MaxNameLen is the longest gem name rubygems.org accepts.
const MaxNameLen = 255

// ValidateName reports why name is not a gem name rubygems.org would accept:
// ASCII letters, digits, '-', '_' and '.', starting with a letter or digit,
// containing at least one letter, at most MaxNameLen characters.
// https://guides.rubygems.org/specification-reference/#name
func ValidateName(name string) error {
	switch {
	case name == "":
		return errors.New("the gem name is empty")
	case len(name) > MaxNameLen:
		return fmt.Errorf("the gem name is longer than %d characters", MaxNameLen)
	}
	letters := false
	for i := 0; i < len(name); i++ {
		ch := name[i]
		letter := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
		letters = letters || letter
		switch {
		case letter, ch >= '0' && ch <= '9':
		case ch == '-' || ch == '_' || ch == '.':
			if i == 0 {
				return errors.New("the gem name must start with a letter or digit")
			}
		default:
			return errors.New("the gem name may only contain ASCII letters, digits, '-', '_' and '.'")
		}
	}
	if !letters {
		return errors.New("the gem name must contain at least one letter")
	}
	if strings.Contains(name, "..") {
		return errors.New("the gem name must not contain \"..\"")
	}
	return nil
}

// NameKey is the form gem names compare under: lowercase.
func NameKey(name string) string {
	return strings.ToLower(name)
}

// NormalizePlatform returns the platform a version is stored under: "ruby"
// when none is given.
func NormalizePlatform(platform string) string {
	if platform == "" {
		return RubyPlatform
	}
	return platform
}

// ParseVersion checks version and platform and returns the canonical key of
// the pair (tombstones.CanonicalVersion): two spellings of one release, such
// as "1.0" and "1.0.0", share it. The platform is part of the key because
// name-1.0 and name-1.0-java are separate gems.
func ParseVersion(version, platform string) (key string, err error) {
	return tombstones.CanonicalVersion(registries.RubyGems, TombstoneVersion(version, platform))
}

// TombstoneVersion is the version string a tombstone is recorded and looked
// up under: "version" for a pure-ruby gem, "version/platform" otherwise.
func TombstoneVersion(version, platform string) string {
	return version + "/" + NormalizePlatform(platform)
}

// BlobPrefix is where a registry's gem files live: content-addressed objects
// under the registry's storage prefix, so purging the registry deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "rubygems/blobs/sha256/"
}

// BlobKey is the object key of a .gem with the given sha256 (hex). A key is
// never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the gems and versions of a purged
// RubyGems registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(registries.RubyGems, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Dependency is one runtime dependency, extracted from the pushed gem's own
// metadata. Requirements is the compact-index form: constraints joined with
// "&", e.g. ">= 12.0&< 14".
type Dependency struct {
	Name         string `json:"name"`
	Requirements string `json:"requirements"`
}

// Package is one gem of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	// Name is the spelling of the first push; the compact index names the gem
	// by it. Lookups use NameKey(Name).
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one pushed version of a gem for one platform.
type Version struct {
	ID       string
	Version  string
	Platform string // RubyPlatform for pure-ruby gems
	// VersionKey is the canonical form of Version and Platform
	// (ParseVersion): a gem holds at most one version per key.
	VersionKey string
	// Dependencies are runtime dependencies only.
	Dependencies []Dependency
	// RubyVersion is required_ruby_version in compact-index form (e.g.
	// ">= 2.7"), empty if unconstrained.
	RubyVersion string
	// ContentDigest is the sha256 of the .gem: the info line's checksum and
	// the key of the blob (BlobKey). Always computed from the pushed bytes.
	ContentDigest string
	SizeBytes     int64
	// PublishedBy is the user id of the pushing principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
}

// Removed reports whether the version was taken out of service: removed by
// `gem yank` or an administrator, or purged afterwards. The compact index
// lists such a version with a "-" prefix and serves neither its info line nor
// its file.
func (v Version) Removed() bool {
	return v.State == StateRemoved || v.State == StatePurged
}

// Filename returns the .gem filename this version is served under:
// name-version.gem, or name-version-platform.gem for a non-ruby platform.
func (v Version) Filename(name string) string {
	if v.Platform == "" || v.Platform == RubyPlatform {
		return name + "-" + v.Version + ".gem"
	}
	return name + "-" + v.Version + "-" + v.Platform + ".gem"
}

// NamedVersion pairs a Version with its gem's name.
type NamedVersion struct {
	Name string
	Version
}

// Store persists the gems of hosted RubyGems registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant finds
// nothing.
type Store interface {
	// ListVersions returns the gem and its ready and removed versions (see
	// Version.Removed), oldest first, and ErrNotFound if the gem has no row or
	// no such version. Pending versions are not listed.
	ListVersions(ctx context.Context, tenantID, registryID, name string) (Package, []Version, error)

	// ListAllVersions returns every ready and removed version of every gem of
	// the registry, ordered by gem name and then oldest first, for the compact
	// index's versions document.
	ListAllVersions(ctx context.Context, tenantID, registryID string) ([]NamedVersion, error)

	// GetByFilename resolves a .gem filename back to its ready version. A
	// platform suffix can contain hyphens, so the filename is matched against
	// name-version[-platform].gem built from each row, never split. ErrNotFound
	// if none matches.
	GetByFilename(ctx context.Context, tenantID, registryID, filename string) (NamedVersion, error)

	// PublishVersion creates the gem row if this is its first version, and
	// publishes v in three steps. It returns ErrVersionExists if the version
	// (or another spelling of it) is published, ErrVersionPending if another
	// push holds its claim, ErrVersionRemoved if it was removed or purged and
	// ErrNameTaken if the gem exists under a different letter case, without
	// calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent push of the same version is refused at once.
	// Then, outside any transaction, store writes the .gem. Then a second short
	// transaction turns the row ready. If store fails the claim is deleted
	// (store must clean up its own partial write). A crash leaves a pending
	// row.
	PublishVersion(ctx context.Context, tenantID, registryID, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// RemoveVersion takes the ready version of version and platform (any
	// spelling sharing its canonical key) out of service: the row becomes
	// removed and a permanent tombstone keeps the version from being pushed
	// again, in one transaction. by is the actor. ErrRemoved if it was removed
	// already, ErrNotFound if there is no such version.
	RemoveVersion(ctx context.Context, tenantID, registryID, name, version, platform, by, reason string) (Package, Version, error)

	// DeleteRegistryRows deletes every gem and version row of the registry,
	// for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
