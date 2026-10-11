// Package postgres is the PostgreSQL implementation of signature.Store.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// Store implements signature.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct{ db *bun.DB }

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

var _ signature.Store = (*Store)(nil)

// Get returns the record only while it was judged against the file's current
// bytes (sig_verified_digest equals the row's sri).
func (s *Store) Get(ctx context.Context, tenantID, storageKey string) (signature.Record, bool, error) {
	var (
		state, scheme, keyID, reason string
		verifiedAt                   sql.NullTime
		provenance                   []byte
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT sig_state, sig_scheme, sig_key_id, sig_reason, sig_verified_at, sig_provenance
		   FROM cached_artifacts
		  WHERE tenant_id = ? AND storage_key = ? AND sig_state <> '' AND sig_verified_digest = sri`,
		tenantID, storageKey).Scan(&state, &scheme, &keyID, &reason, &verifiedAt, &provenance)
	if errors.Is(err, sql.ErrNoRows) {
		return signature.Record{}, false, nil
	}
	if err != nil {
		return signature.Record{}, false, err
	}
	if scheme == "" {
		scheme = registry.SchemeSignature // kept before schemes existed
	}
	return signature.Record{State: signature.State(state), Scheme: scheme, KeyID: keyID, Reason: reason, VerifiedAt: verifiedAt.Time, Provenance: decodeProvenance(provenance)}, true, nil
}

// Put records rec against the file's current bytes.
func (s *Store) Put(ctx context.Context, tenantID, storageKey string, rec signature.Record) error {
	provenance, err := encodeProvenance(rec.Provenance)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE cached_artifacts
		    SET sig_state = ?, sig_scheme = ?, sig_key_id = ?, sig_reason = ?, sig_verified_digest = sri, sig_verified_at = ?, sig_provenance = ?
		  WHERE tenant_id = ? AND storage_key = ?`,
		string(rec.State), rec.Scheme, rec.KeyID, rec.Reason, rec.VerifiedAt, provenance, tenantID, storageKey)
	return err
}

// encodeProvenance is p as the jsonb column holds it; nil is SQL NULL.
func encodeProvenance(p *registry.Provenance) (any, error) {
	if p == nil {
		return nil, nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

// decodeProvenance reads the jsonb column back. A NULL or unreadable value is
// no provenance: the rest of the record still stands.
func decodeProvenance(raw []byte) *registry.Provenance {
	if len(raw) == 0 {
		return nil
	}
	var p registry.Provenance
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil
	}
	return &p
}

// GetAttestation returns the build attestation record only while it was judged
// against the file's current bytes.
func (s *Store) GetAttestation(ctx context.Context, tenantID, storageKey string) (signature.Record, bool, error) {
	var (
		state, keyID, reason string
		verifiedAt           sql.NullTime
		provenance           []byte
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT att_state, att_key_id, att_reason, att_verified_at, att_provenance
		   FROM cached_artifacts
		  WHERE tenant_id = ? AND storage_key = ? AND att_state <> '' AND att_verified_digest = sri`,
		tenantID, storageKey).Scan(&state, &keyID, &reason, &verifiedAt, &provenance)
	if errors.Is(err, sql.ErrNoRows) {
		return signature.Record{}, false, nil
	}
	if err != nil {
		return signature.Record{}, false, err
	}
	return signature.Record{State: signature.State(state), Scheme: registry.SchemeAttestation, KeyID: keyID, Reason: reason, VerifiedAt: verifiedAt.Time, Provenance: decodeProvenance(provenance)}, true, nil
}

// PutAttestation records rec against the file's current bytes.
func (s *Store) PutAttestation(ctx context.Context, tenantID, storageKey string, rec signature.Record) error {
	provenance, err := encodeProvenance(rec.Provenance)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE cached_artifacts
		    SET att_state = ?, att_key_id = ?, att_reason = ?, att_verified_digest = sri, att_verified_at = ?, att_provenance = ?
		  WHERE tenant_id = ? AND storage_key = ?`,
		string(rec.State), rec.KeyID, rec.Reason, rec.VerifiedAt, provenance, tenantID, storageKey)
	return err
}

type keyJSON struct {
	ID        string    `json:"id"`
	Algorithm string    `json:"algorithm"`
	PublicKey []byte    `json:"public_key"`
	Expires   time.Time `json:"expires"`
}

// Keys returns the keys last stored for the registry.
func (s *Store) Keys(ctx context.Context, tenantID, registryID string) ([]registry.SigningKey, time.Time, bool, error) {
	var (
		raw        []byte
		fetchedAt  time.Time
		storedKeys []keyJSON
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT keys, fetched_at FROM upstream_signing_keys WHERE tenant_id = ? AND registry_id = ?`,
		tenantID, registryID).Scan(&raw, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	if err := json.Unmarshal(raw, &storedKeys); err != nil {
		return nil, time.Time{}, false, err
	}
	keys := make([]registry.SigningKey, len(storedKeys))
	for i, k := range storedKeys {
		keys[i] = registry.SigningKey{ID: k.ID, Algorithm: k.Algorithm, PublicKey: k.PublicKey, Expires: k.Expires}
	}
	return keys, fetchedAt, true, nil
}

// PutKeys stores the keys the registry's upstream published.
func (s *Store) PutKeys(ctx context.Context, tenantID, registryID string, keys []registry.SigningKey, fetchedAt time.Time) error {
	stored := make([]keyJSON, len(keys))
	for i, k := range keys {
		stored[i] = keyJSON{ID: k.ID, Algorithm: k.Algorithm, PublicKey: k.PublicKey, Expires: k.Expires}
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO upstream_signing_keys (tenant_id, registry_id, keys, fetched_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (tenant_id, registry_id) DO UPDATE SET keys = EXCLUDED.keys, fetched_at = EXCLUDED.fetched_at`,
		tenantID, registryID, string(raw), fetchedAt)
	return err
}
