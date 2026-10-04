// Package signingkeys holds the public OpenPGP and RSA keys a tenant
// registers on a hosted registry, and verifies signatures against them. kurra
// only verifies: it never stores private keys and never signs.
package signingkeys

import (
	"context"
	"errors"
	"time"
)

// Key types. OpenPGP keys sign apt and Terraform metadata; RSA keys sign
// Alpine apk indexes.
const (
	KeyTypeOpenPGP = "openpgp"
	KeyTypeRSA     = "rsa"
)

// Key is a registered public key. PublicKey is the armored public key and
// nothing else; a revoked key stays as a record with RevokedAt set.
type Key struct {
	ID           string     `json:"id"`
	TenantID     string     `json:"tenant_id"`
	RegistryID   string     `json:"registry_id"`
	KeyType      string     `json:"key_type"`
	Label        string     `json:"label"`
	PublicKey    string     `json:"public_key"`
	Fingerprint  string     `json:"fingerprint"`
	KeyID        string     `json:"key_id"`
	Algorithm    string     `json:"algorithm"`
	Bits         int        `json:"bits"`
	CreatedAtKey time.Time  `json:"created_at_key"`
	ExpiresAtKey *time.Time `json:"expires_at_key"`
	AddedBy      string     `json:"added_by"`
	AddedAt      time.Time  `json:"added_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
} //@name RegistrySigningKey

// ErrNotFound is returned when the registry or key is not the tenant's.
var ErrNotFound = errors.New("signingkeys: not found")

// ErrNotHosted is returned when adding a key to a registry that is not
// hosted.
var ErrNotHosted = errors.New("signingkeys: only hosted registries have signing keys")

// ErrRegistryInactive is returned when adding a key to a removed or purged
// registry.
var ErrRegistryInactive = errors.New("signingkeys: registry is not active")

// ErrDuplicate is returned when a key with the same fingerprint is already
// registered on the registry, revoked or not.
var ErrDuplicate = errors.New("signingkeys: key is already registered on this registry")

// ErrAlreadyRevoked is returned when revoking a key twice.
var ErrAlreadyRevoked = errors.New("signingkeys: key is already revoked")

// Store persists registered keys. Methods take the tenant id and treat
// another tenant's rows as absent.
type Store interface {
	// Add registers parsed keys on a hosted registry, all or none. A
	// fingerprint already on the registry is ErrDuplicate.
	Add(ctx context.Context, tenantID, registryID, label, addedBy string, keys []ParsedKey) ([]Key, error)
	// List returns a registry's keys, oldest first, revoked ones included.
	List(ctx context.Context, tenantID, registryID string) ([]Key, error)
	// Revoke marks a key revoked; it works in any registry state.
	Revoke(ctx context.Context, tenantID, registryID, id string) (Key, error)
}
