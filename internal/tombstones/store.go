package tombstones

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// Kind says how a version left its registry.
type Kind string

const (
	// KindRemoved is an admin removal that can still be restored: the
	// content is kept until it is purged.
	KindRemoved Kind = "removed"
	// KindPurged is a removal whose content is gone. It is never cleared.
	KindPurged Kind = "purged"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return k == KindRemoved || k == KindPurged }

// Tombstone is the permanent record that a name and version were removed
// from a registry. Republishing the same name and version would change the
// bytes behind existing lockfiles, so the registry refuses it. Name and
// version are the canonical keys, not the spellings clients used.
type Tombstone struct {
	ID         string              `json:"id"`
	TenantID   string              `json:"tenant_id"`
	RegistryID string              `json:"registry_id"`
	Ecosystem  ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	NameKey    string              `json:"name_key"`
	VersionKey string              `json:"version_key"`
	Kind       Kind                `json:"kind" enums:"removed,purged"`
	Reason     string              `json:"reason"`
	CreatedBy  string              `json:"created_by"`
	CreatedAt  time.Time           `json:"created_at"`
} //@name Tombstone

// ErrNotFound is returned when the registry is not a registry of the
// tenant, or does not have the ecosystem the call named.
var ErrNotFound = errors.New("tombstones: registry not found")

// ErrInvalidName is returned for a package name the ecosystem cannot have.
var ErrInvalidName = errors.New("tombstones: invalid package name")

// ErrInvalidKind is returned for a kind other than removed or purged.
var ErrInvalidKind = errors.New("tombstones: invalid kind")

// Filter narrows List. Limit <= 0 means the default page size.
type Filter struct {
	Kind Kind
	// Name keeps one package's tombstones; it is canonicalised for the
	// registry's ecosystem.
	Name   string
	Cursor string
	Limit  int
}

// Page is one page of List results.
type Page struct {
	Records    []Tombstone
	NextCursor string
	HasMore    bool
}

// Store persists tombstones. Every method is scoped to one tenant and one of
// its registries; another tenant's registry is ErrNotFound.
//
// A tombstone is permanent. The only way a row leaves the store is
// ClearRemoved, which deletes a removed tombstone when a restore makes the
// version available again; a purged tombstone is never cleared. Rows go away
// with their tenant.
type Store interface {
	// Add records the tombstone for name and version in the registry. It
	// is idempotent and safe under concurrency: an existing tombstone is
	// returned with created false. Adding kind purged to a removed
	// tombstone makes it purged (a purge keeps the tombstone for good); a
	// removed add never downgrades a purged one. ErrNotTombstonable for
	// versions that are not immutable, ErrInvalidVersion for unparsable
	// ones.
	Add(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string, kind Kind, reason, createdBy string) (t Tombstone, created bool, err error)

	// IsTombstoned reports whether the version, in any spelling, has a
	// tombstone in the registry. A version that cannot be tombstoned (a
	// SNAPSHOT) is not tombstoned; an unparsable one is an error wrapping
	// ErrInvalidVersion so the caller decides what to do.
	IsTombstoned(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (bool, error)

	// ClearRemoved deletes the tombstone for the version if it is a removed
	// one and reports whether it did. A purged tombstone, or none, leaves
	// the store unchanged and reports false.
	ClearRemoved(ctx context.Context, tenantID, registryID string, ecosystem ecosystem.Ecosystem, name, version string) (cleared bool, err error)

	// List returns a registry's tombstones ordered by name and version.
	List(ctx context.Context, tenantID, registryID string, filter Filter) (Page, error)
}
