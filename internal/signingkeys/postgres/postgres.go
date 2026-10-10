// Package postgres is the PostgreSQL implementation of signingkeys.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// Store implements signingkeys.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

type dbKey struct {
	bun.BaseModel `bun:"table:registry_signing_keys,alias:sk"`

	ID           string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID     string     `bun:"tenant_id,type:uuid,notnull"`
	RegistryID   string     `bun:"registry_id,type:uuid,notnull"`
	KeyType      string     `bun:"key_type,notnull"`
	Label        string     `bun:"label,notnull"`
	PublicKey    string     `bun:"public_key,notnull"`
	Fingerprint  string     `bun:"fingerprint,notnull"`
	KeyID        string     `bun:"key_id,notnull"`
	Algorithm    string     `bun:"algorithm,notnull"`
	Bits         int        `bun:"bits,notnull"`
	CreatedAtKey time.Time  `bun:"created_at_key,notnull"`
	ExpiresAtKey *time.Time `bun:"expires_at_key"`
	AddedBy      string     `bun:"added_by,notnull"`
	AddedAt      time.Time  `bun:"added_at,notnull,default:now()"`
	RevokedAt    *time.Time `bun:"revoked_at"`
}

func (k dbKey) toDomain() signingkeys.Key {
	return signingkeys.Key{
		ID: k.ID, TenantID: k.TenantID, RegistryID: k.RegistryID, KeyType: k.KeyType, Label: k.Label,
		PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, KeyID: k.KeyID, Algorithm: k.Algorithm,
		Bits: k.Bits, CreatedAtKey: k.CreatedAtKey, ExpiresAtKey: k.ExpiresAtKey,
		AddedBy: k.AddedBy, AddedAt: k.AddedAt, RevokedAt: k.RevokedAt,
	}
}

func (s *Store) Add(ctx context.Context, tenantID, registryID, label, addedBy string, keys []signingkeys.ParsedKey) ([]signingkeys.Key, error) {
	var out []signingkeys.Key
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// FOR SHARE keeps the registry from being removed while the keys
		// are added.
		var state string
		err := tx.NewRaw(`SELECT state FROM registries WHERE id = ? AND tenant_id = ? FOR SHARE`,
			registryID, tenantID).Scan(ctx, &state)
		if errors.Is(err, sql.ErrNoRows) || isPgError(err, "22P02") {
			return signingkeys.ErrNotFound
		}
		if err != nil {
			return err
		}
		// A hosted registry's keys verify what is uploaded to it; a mirror's verify
		// what its upstream publishes. Which ecosystems take either is the API's call.
		if state != string(registries.StateActive) {
			return signingkeys.ErrRegistryInactive
		}
		out = out[:0]
		for _, k := range keys {
			keyType := k.KeyType
			if keyType == "" {
				keyType = signingkeys.KeyTypeOpenPGP
			}
			row := &dbKey{
				TenantID: tenantID, RegistryID: registryID, KeyType: keyType, Label: label,
				PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, KeyID: k.KeyID, Algorithm: k.Algorithm,
				Bits: k.Bits, CreatedAtKey: k.CreatedAt, ExpiresAtKey: k.ExpiresAt, AddedBy: addedBy,
			}
			if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
				if isPgError(err, "23505") {
					return signingkeys.ErrDuplicate
				}
				return err
			}
			out = append(out, row.toDomain())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) List(ctx context.Context, tenantID, registryID string) ([]signingkeys.Key, error) {
	exists, err := s.db.NewSelect().TableExpr("registries").
		Where("id = ? AND tenant_id = ?", registryID, tenantID).Exists(ctx)
	if isPgError(err, "22P02") || err == nil && !exists {
		return nil, signingkeys.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var rows []dbKey
	if err := s.db.NewSelect().Model(&rows).
		Where("registry_id = ? AND tenant_id = ?", registryID, tenantID).
		OrderExpr("added_at, id").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]signingkeys.Key, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) Revoke(ctx context.Context, tenantID, registryID, id string) (signingkeys.Key, error) {
	row := new(dbKey)
	err := s.db.NewUpdate().Model(row).
		Set("revoked_at = now()").
		Where("id = ? AND registry_id = ? AND tenant_id = ? AND revoked_at IS NULL", id, registryID, tenantID).
		Returning("*").Scan(ctx)
	switch {
	case err == nil:
		return row.toDomain(), nil
	case isPgError(err, "22P02"):
		return signingkeys.Key{}, signingkeys.ErrNotFound
	case !errors.Is(err, sql.ErrNoRows):
		return signingkeys.Key{}, err
	}
	// Nothing updated: either absent for this tenant, or already revoked.
	exists, err := s.db.NewSelect().Model((*dbKey)(nil)).
		Where("id = ? AND registry_id = ? AND tenant_id = ?", id, registryID, tenantID).Exists(ctx)
	if err != nil {
		return signingkeys.Key{}, err
	}
	if exists {
		return signingkeys.Key{}, signingkeys.ErrAlreadyRevoked
	}
	return signingkeys.Key{}, signingkeys.ErrNotFound
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

var _ signingkeys.Store = (*Store)(nil)
