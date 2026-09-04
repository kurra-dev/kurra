package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// dbAttestation is the terraform_provider_attestations row model.
// KeyID/KeyName/KeyEmail/KeyCreatedAt/KeyExpiresAt are the signing key's
// public identity (terraform.SigningKeyInfo) — nullable because a row
// recorded before this feature existed only ever populated
// key_fingerprint.
type dbAttestation struct {
	bun.BaseModel `bun:"table:terraform_provider_attestations,alias:a"`

	ID             int64      `bun:"id,pk,autoincrement"`
	TenantID       string     `bun:"tenant_id,notnull"`
	Namespace      string     `bun:"namespace,notnull"`
	Type           string     `bun:"type,notnull"`
	Version        string     `bun:"version,notnull"`
	Platform       string     `bun:"platform,notnull"`
	Status         string     `bun:"status,notnull,default:'verified'"`
	KeyFingerprint string     `bun:"key_fingerprint,notnull"`
	KeyID          string     `bun:"key_id"`
	KeyName        string     `bun:"key_name"`
	KeyEmail       string     `bun:"key_email"`
	KeyCreatedAt   *time.Time `bun:"key_created_at"`
	KeyExpiresAt   *time.Time `bun:"key_expires_at"`
	VerifiedAt     time.Time  `bun:"verified_at,notnull"`
}
