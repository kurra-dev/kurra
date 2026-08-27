// Package postgres is the PostgreSQL implementation of auth.TokenStore.
package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/tenancy"
)

// Store implements auth.TokenStore against a *sql.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *sql.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *sql.DB) *Store {
	return &Store{db: database}
}

func (s *Store) CreateToken(ctx context.Context, tenantID, projectID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		return auth.Token{}, err
	}

	var projectArg, createdByArg any
	if projectID != "" {
		projectArg = projectID
	}
	if createdBy != "" {
		createdByArg = createdBy
	}

	var t auth.Token
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO api_tokens (tenant_id, project_id, name, token_hash, role, created_by)
		VALUES ($1, $2, $3, $4, $5::membership_role, $6)
		RETURNING id, tenant_id, coalesce(project_id::text, ''), name, role, created_at
	`, tenantID, projectArg, name, hash, role, createdByArg,
	).Scan(&t.ID, &t.TenantID, &t.ProjectID, &t.Name, &t.Role, &t.CreatedAt)
	if err != nil {
		return auth.Token{}, err
	}
	t.Plaintext = plaintext
	return t, nil
}

func (s *Store) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	hash := auth.HashToken(plaintext)

	var p auth.Principal
	var projectID, userID sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT tenant_id, coalesce(project_id::text, ''), coalesce(created_by::text, ''), role
		FROM api_tokens
		WHERE token_hash = $1 AND revoked_at IS NULL
	`, hash).Scan(&p.TenantID, &projectID, &userID, &p.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Principal{}, err
	}
	p.ProjectID = projectID.String
	p.UserID = userID.String

	// Best-effort last-used tracking; a failure here shouldn't fail the
	// request that's already been authenticated.
	_, _ = s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE token_hash = $1`, hash)

	return p, nil
}

func (s *Store) RevokeToken(ctx context.Context, tenantID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

var _ auth.TokenStore = (*Store)(nil)
