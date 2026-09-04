// Package postgres is the PostgreSQL implementation of
// terraform.AttestationRecorder/AttestationReader, built on bun
// (github.com/uptrace/bun) — same construction as
// internal/ociimage/postgres.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registry/terraform"
)

// Store implements terraform.AttestationRecorder and
// terraform.AttestationReader against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// RecordVerification upserts one (tenant, namespace, type, version,
// platform)'s verification result — re-verifying the same archive (a
// second tenant's first request for it, since verification is keyed by
// art identity, not tenant, but recorded per tenant for RBAC-scoped
// reads) overwrites rather than duplicating.
func (s *Store) RecordVerification(ctx context.Context, tenantID, namespace, typ, version, platform string, key terraform.SigningKeyInfo, verifiedAt time.Time) error {
	createdAt := key.CreatedAt
	row := &dbAttestation{
		TenantID:       tenantID,
		Namespace:      namespace,
		Type:           typ,
		Version:        version,
		Platform:       platform,
		KeyFingerprint: key.Fingerprint,
		KeyID:          key.KeyID,
		KeyName:        key.Name,
		KeyEmail:       key.Email,
		KeyCreatedAt:   &createdAt,
		KeyExpiresAt:   key.ExpiresAt,
		VerifiedAt:     verifiedAt,
	}
	// "a" is the model's bun alias (dbAttestation's bun.BaseModel tag),
	// not the literal table name — same gotcha
	// internal/ociimage/postgres.Store.RecordTag documents for its own ON
	// CONFLICT clause.
	_, err := s.db.NewInsert().
		Model(row).
		On("CONFLICT (tenant_id, namespace, type, version, platform) DO UPDATE").
		Set("status = EXCLUDED.status").
		Set("key_fingerprint = EXCLUDED.key_fingerprint").
		Set("key_id = EXCLUDED.key_id").
		Set("key_name = EXCLUDED.key_name").
		Set("key_email = EXCLUDED.key_email").
		Set("key_created_at = EXCLUDED.key_created_at").
		Set("key_expires_at = EXCLUDED.key_expires_at").
		Set("verified_at = EXCLUDED.verified_at").
		Exec(ctx)
	return err
}

// GetVerification returns the recorded result for one archive, if any.
func (s *Store) GetVerification(ctx context.Context, tenantID, namespace, typ, version, platform string) (terraform.AttestationResult, bool, error) {
	row := new(dbAttestation)
	err := s.db.NewSelect().
		Model(row).
		Where("tenant_id = ?", tenantID).
		Where("namespace = ?", namespace).
		Where("type = ?", typ).
		Where("version = ?", version).
		Where("platform = ?", platform).
		Limit(1).
		Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return terraform.AttestationResult{}, false, nil
		}
		return terraform.AttestationResult{}, false, err
	}
	key := terraform.SigningKeyInfo{
		KeyID:       row.KeyID,
		Fingerprint: row.KeyFingerprint,
		Name:        row.KeyName,
		Email:       row.KeyEmail,
		ExpiresAt:   row.KeyExpiresAt,
	}
	if row.KeyCreatedAt != nil {
		key.CreatedAt = *row.KeyCreatedAt
	}
	return terraform.AttestationResult{Key: key, VerifiedAt: row.VerifiedAt}, true, nil
}

var (
	_ terraform.AttestationRecorder = (*Store)(nil)
	_ terraform.AttestationReader   = (*Store)(nil)
)
