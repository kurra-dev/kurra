// Package postgres is the database-backed oauthcode.Store, shared by every
// replica.
package postgres

import (
	"context"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/oauthcode"
)

// Store implements oauthcode.Store against the database.
type Store struct{ db *bun.DB }

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store { return &Store{db: database} }

var _ oauthcode.Store = (*Store)(nil)

// Consume implements oauthcode.Store. The insert is atomic, so exactly one
// caller across all replicas sees a new row. Expired rows are swept on the
// way; with a minutes-long TTL the table stays tiny.
func (s *Store) Consume(ctx context.Context, nonce string, expiresAt time.Time) (bool, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM oauth_consumed_codes WHERE expires_at < now()`); err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO oauth_consumed_codes (nonce, expires_at) VALUES (?, ?) ON CONFLICT (nonce) DO NOTHING`,
		nonce, expiresAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}
