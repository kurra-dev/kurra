package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// dbAttestation is the terraform_provider_attestations row model.
type dbAttestation struct {
	bun.BaseModel `bun:"table:terraform_provider_attestations,alias:a"`

	ID             int64     `bun:"id,pk,autoincrement"`
	TenantID       string    `bun:"tenant_id,notnull"`
	Namespace      string    `bun:"namespace,notnull"`
	Type           string    `bun:"type,notnull"`
	Version        string    `bun:"version,notnull"`
	Platform       string    `bun:"platform,notnull"`
	Status         string    `bun:"status,notnull,default:'verified'"`
	KeyFingerprint string    `bun:"key_fingerprint,notnull"`
	VerifiedAt     time.Time `bun:"verified_at,notnull"`
}
