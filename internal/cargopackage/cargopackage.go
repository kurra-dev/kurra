// Package cargopackage is the Cargo crates published to a hosted Cargo
// registry. kurra is the origin for these: there is no upstream to defer to.
// Every crate and version belongs to one registry (internal/registries) of one
// tenant, so the same crate name in two hosted registries is two independent
// crates. See docs/cargo/README.md.
package cargopackage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// ErrNotFound is returned by a Store lookup when the requested crate or
// version doesn't exist (or isn't ready).
var ErrNotFound = errors.New("cargopackage: not found")

// ErrVersionExists is returned by PublishVersion when this version, or
// another spelling of it (1.0.0+a and 1.0.0+b are one version), is already
// published. Crate versions are immutable once published, as on crates.io;
// only yank and unyank change anything afterwards.
var ErrVersionExists = errors.New("cargopackage: version already published")

// ErrVersionPending is returned by PublishVersion when another publish of the
// same version holds the claim and has not finished.
var ErrVersionPending = errors.New("cargopackage: another publish of this version is in progress")

// ErrVersionRemoved is returned by PublishVersion when the version was
// removed (or purged) earlier: lockfiles may already pin it, so the same
// name and version is never published again.
var ErrVersionRemoved = errors.New("cargopackage: version was removed and cannot be published again")

// ErrClaimLost is returned by PublishVersion when the publish's pending claim
// disappeared before the publish finished. Nothing was published.
var ErrClaimLost = errors.New("cargopackage: the publish took too long and its claim expired")

// Version states. A version is pending while its publish is in flight (the
// row is the claim on the name and version), ready once published, removed
// after a soft removal and purged once its content is deleted. Reads see only
// ready versions.
const (
	StatePending = "pending"
	StateReady   = "ready"
	StateRemoved = "removed"
	StatePurged  = "purged"
)

// MaxNameLen is the longest crate name crates.io accepts.
const MaxNameLen = 64

// reservedNames are names crates.io refuses (compared by NameKey): Rust
// keywords, the standard crates and the names Windows reserves for devices.
// https://github.com/rust-lang/crates.io/blob/main/crates/crates_io_database/src/models/krate.rs
var reservedNames = func() map[string]bool {
	set := map[string]bool{}
	for _, n := range []string{
		"abstract", "alignof", "as", "become", "box", "break", "const", "continue", "crate", "do", "else", "enum",
		"extern", "false", "final", "fn", "for", "if", "impl", "in", "let", "loop", "macro", "match", "mod", "move",
		"mut", "offsetof", "override", "priv", "proc", "pub", "pure", "ref", "return", "self", "sizeof", "static",
		"struct", "super", "trait", "true", "type", "typeof", "unsafe", "unsized", "use", "virtual", "where",
		"while", "yield",
		"alloc", "core", "proc-macro", "std", "test",
		"nul", "con", "prn", "aux",
	} {
		set[n] = true
	}
	for i := 1; i <= 9; i++ {
		set[fmt.Sprintf("com%d", i)] = true
		set[fmt.Sprintf("lpt%d", i)] = true
	}
	return set
}()

// ValidateName reports why name is not a crate name crates.io would accept:
// ASCII letters, digits, '-' and '_' only, a letter first, at most
// MaxNameLen characters, and not a reserved word.
// https://doc.rust-lang.org/cargo/reference/registry-index.html#index-files
func ValidateName(name string) error {
	switch {
	case name == "":
		return errors.New("the crate name is empty")
	case len(name) > MaxNameLen:
		return fmt.Errorf("the crate name is longer than %d characters", MaxNameLen)
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		letter := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
		switch {
		case i == 0 && !letter:
			return errors.New("the crate name must start with a letter")
		case letter, ch >= '0' && ch <= '9', ch == '-', ch == '_':
		default:
			return errors.New("the crate name may only contain ASCII letters, digits, '-' and '_'")
		}
	}
	if reservedNames[NameKey(name)] {
		return fmt.Errorf("%q is a reserved name", name)
	}
	return nil
}

// NameKey is the form crates compare under: lowercase with '_' and '-' the
// same character, as crates.io treats them. "Foo_Bar" and "foo-bar" are one
// crate.
func NameKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "_", "-")
}

// ParseVersion checks that version is a semantic version, the only kind
// Cargo has, and returns its canonical key (tombstones.CanonicalVersion): two
// spellings of one version, such as "1.0.0+a" and "1.0.0+b", share it.
func ParseVersion(version string) (key string, err error) {
	if _, err := semver.StrictNewVersion(version); err != nil {
		return "", fmt.Errorf("%q is not a semantic version: %w", version, err)
	}
	return tombstones.CanonicalVersion(registries.Cargo, version)
}

// BlobPrefix is where a registry's crate files live: content-addressed
// objects under the registry's storage prefix, so purging the registry
// deletes them.
func BlobPrefix(registryID string) string {
	return registries.StoragePrefix(registryID) + "cargo/blobs/sha256/"
}

// BlobKey is the object key of a .crate with the given sha256 (hex). A key is
// never rewritten with different bytes.
func BlobKey(registryID, sha256Hex string) string {
	return BlobPrefix(registryID) + sha256Hex
}

// NewPurgeHook is the hook that deletes the crates and versions of a purged
// Cargo registry; register it with the registries purger.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(registries.Cargo, func(ctx context.Context, r registries.Registry) error {
		_, err := s.DeleteRegistryRows(ctx, r.TenantID, r.ID)
		return err
	})
}

// Package is one published crate of a registry.
type Package struct {
	ID         string
	TenantID   string
	RegistryID string
	// Name is the spelling of the first publish; the sparse index names the
	// crate by it. Lookups use NameKey(Name).
	Name string
	// Revision counts the changes to what the crate's index file shows:
	// every publish and every yank or unyank that changed a flag. The
	// index's ETag derives from it, so a conditional request is answered
	// from the crate row alone.
	Revision  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Version is one published version of a Package.
type Version struct {
	ID      string
	Version string
	// VersionKey is the canonical form of Version (ParseVersion): a crate
	// holds at most one version per key.
	VersionKey string
	// Metadata is the publish payload's own metadata JSON object
	// (deps/features/links/rust_version/...) verbatim — kept so the
	// sparse-index line can be regenerated from it on every read. Never
	// trusted for ContentDigest, which is always computed from the uploaded
	// .crate bytes.
	Metadata map[string]any
	// ContentDigest is the sha256 of the .crate: the index line's "cksum" and
	// the key of the blob (BlobKey).
	ContentDigest string
	SizeBytes     int64
	Yanked        bool
	// PublishedBy is the user id of the publishing principal, if it has one.
	PublishedBy  string
	State        string
	PendingSince *time.Time
	RemovedAt    *time.Time
	RemovedBy    string
	CreatedAt    time.Time
	// PublishedAt is when the version became ready: the index's pubtime,
	// which no later change (yank, unyank) alters.
	PublishedAt time.Time
}

// Store persists the crates of hosted Cargo registries. Every method is
// scoped to one registry of one tenant; a registry id of another tenant finds
// nothing.
type Store interface {
	// GetPackage returns ErrNotFound if the registry has no crate named
	// name (in any spelling NameKey equates).
	GetPackage(ctx context.Context, tenantID, registryID, name string) (Package, error)

	// PublishVersion creates the crate row if this is its first version, and
	// publishes v in three steps. It returns ErrVersionExists if the version
	// (or another spelling of it) is published, ErrVersionPending if another
	// publish holds its claim, and ErrVersionRemoved if it was removed or
	// purged, without calling store.
	//
	// First a short transaction inserts v as a pending row: the unique key is
	// the claim, so a concurrent publish of the same version is refused at
	// once. Then, outside any transaction, store writes the .crate. Then a
	// second short transaction turns the row ready. If store fails the claim
	// is deleted (store must clean up its own partial write). A crash leaves a
	// pending row.
	PublishVersion(ctx context.Context, tenantID, registryID, name string, v Version, store func(ctx context.Context) error) (Package, Version, error)

	// GetVersion returns the ready version spelled exactly version, and
	// ErrNotFound for any other state or a version that doesn't exist.
	GetVersion(ctx context.Context, tenantID, registryID, name, version string) (Version, error)

	// ListVersions returns the crate and its ready versions, oldest first,
	// and ErrNotFound if the crate has no row or no ready version.
	ListVersions(ctx context.Context, tenantID, registryID, name string) (Package, []Version, error)

	// SetYanked flips the yanked flag of a ready version (cargo yank and
	// unyank, the one change crates.io allows on a published version).
	// changed is false when the flag already had that value, and then the
	// crate's revision is left alone. ErrNotFound if the version doesn't
	// exist or isn't ready.
	SetYanked(ctx context.Context, tenantID, registryID, name, version string, yanked bool) (v Version, changed bool, err error)

	// DeleteRegistryRows deletes every crate and version row of the registry,
	// for a purged registry. It is idempotent.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) (int, error)
}
