// Package rubygemspackage is a tenant's own published gems: unlike
// internal/registry/rubygems's mirror of rubygems.org, kurra is the
// origin for whatever a tenant pushes here. RubyGems has one fixed
// public upstream, so (unlike composer/rpm) rows are scoped by tenant
// alone, and internal/rubygemshosted merges them into the mirrored
// compact index rather than dispatching per-upstream.
package rubygemspackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when the requested gem or version doesn't exist.
var ErrNotFound = errors.New("rubygemspackage: not found")

// ErrVersionExists is returned by PutVersion when this exact (gem,
// version, platform) is already pushed — immutable once published (yank
// hides a version, never replaces its content).
var ErrVersionExists = errors.New("rubygemspackage: version already published")

// Dependency is one runtime dependency, extracted from the pushed gem's
// own metadata. Requirements is the compact-index form: constraints
// joined with "&", e.g. ">= 12.0&< 14".
type Dependency struct {
	Name         string `json:"name"`
	Requirements string `json:"requirements"`
}

// Version is one pushed version of a gem.
type Version struct {
	ID       string
	Version  string
	Platform string // "ruby" for pure-ruby gems
	// Dependencies are runtime dependencies only.
	Dependencies []Dependency
	// RubyVersion is required_ruby_version in compact-index form (e.g.
	// ">= 2.7"), empty if unconstrained.
	RubyVersion   string
	ContentDigest string // sha256 of the .gem; also its blob storage key
	SizeBytes     int64
	Yanked        bool
	CreatedAt     time.Time
}

// Filename returns the .gem filename this version is served under:
// name-version.gem, or name-version-platform.gem for a non-ruby platform.
func (v Version) Filename(name string) string {
	if v.Platform == "" || v.Platform == "ruby" {
		return name + "-" + v.Version + ".gem"
	}
	return name + "-" + v.Version + "-" + v.Platform + ".gem"
}

// NamedVersion pairs a Version with its gem's name.
type NamedVersion struct {
	Name string
	Version
}

// Store persists a tenant's published gems.
type Store interface {
	// ListVersions returns ErrNotFound if the gem itself doesn't exist,
	// oldest first.
	ListVersions(ctx context.Context, tenantID, name string) ([]Version, error)

	// ListAllVersions returns every version of every gem the tenant has
	// pushed, grouped-friendly (ordered by name, then oldest first) — for
	// merging into the global compact-index `versions` document.
	ListAllVersions(ctx context.Context, tenantID string) ([]NamedVersion, error)

	// GetByFilename resolves a .gem filename back to its version (a
	// platform suffix can contain hyphens, so this is matched in SQL
	// against name-version[-platform].gem, never split). ErrNotFound if
	// none matches.
	GetByFilename(ctx context.Context, tenantID, filename string) (NamedVersion, error)

	// PutVersion creates the gem row if needed and inserts v. Returns
	// ErrVersionExists if (name, version, platform) is already pushed,
	// without calling store.
	//
	// The inserted row is the push's claim:
	// store writes the .gem after the insert
	// and before commit, so a concurrent push of the same version waits on
	// the claim and then gets ErrVersionExists. If store fails, nothing is
	// committed; store must clean up its own partial write before
	// returning, while the claim is still held.
	PutVersion(ctx context.Context, tenantID, name string, v Version, store func(ctx context.Context) error) error

	// SetYanked flips the yanked flag; ErrNotFound if no such version.
	SetYanked(ctx context.Context, tenantID, name, version, platform string, yanked bool) error
}
