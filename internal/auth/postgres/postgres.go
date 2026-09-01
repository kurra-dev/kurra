// Package postgres is the PostgreSQL implementation of auth.TokenStore,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements auth.TokenStore against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) CreateToken(ctx context.Context, tenantID, projectID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		return auth.Token{}, err
	}

	row := &apiToken{
		TenantID:  tenantID,
		ProjectID: strPtr(projectID),
		Name:      name,
		TokenHash: hash,
		Role:      role,
		CreatedBy: strPtr(createdBy),
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return auth.Token{}, err
	}

	return auth.Token{
		ID:        row.ID,
		TenantID:  row.TenantID,
		ProjectID: strVal(row.ProjectID),
		Name:      row.Name,
		Role:      row.Role,
		Plaintext: plaintext,
		CreatedAt: row.CreatedAt,
	}, nil
}

func (s *Store) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	hash := auth.HashToken(plaintext)

	row := new(apiToken)
	err := s.db.NewSelect().Model(row).
		Where("token_hash = ?", hash).
		Where("revoked_at IS NULL").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	if err != nil {
		return auth.Principal{}, err
	}

	// Resolved via a join against tenants rather than duplicated onto
	// api_tokens itself — avoids drift if a tenant's org ever changed.
	var organizationID string
	if err := s.db.NewSelect().Table("tenants").
		Column("organization_id").
		Where("id = ?", row.TenantID).
		Scan(ctx, &organizationID); err != nil {
		return auth.Principal{}, err
	}

	// Best-effort; a failure here shouldn't fail a request that already
	// authenticated successfully.
	_, _ = s.db.NewUpdate().Model((*apiToken)(nil)).
		Set("last_used_at = now()").
		Where("token_hash = ?", hash).
		Exec(ctx)

	return auth.Principal{
		TenantID:       row.TenantID,
		OrganizationID: organizationID,
		ProjectID:      strVal(row.ProjectID),
		UserID:         strVal(row.CreatedBy),
		Role:           row.Role,
		TokenID:        row.ID,
	}, nil
}

func (s *Store) ListTokens(ctx context.Context, tenantID string) ([]auth.Token, error) {
	var rows []apiToken
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("revoked_at IS NULL").
		Order("created_at ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	tokens := make([]auth.Token, len(rows))
	for i, row := range rows {
		tokens[i] = auth.Token{
			ID:         row.ID,
			TenantID:   row.TenantID,
			ProjectID:  strVal(row.ProjectID),
			Name:       row.Name,
			Role:       row.Role,
			CreatedAt:  row.CreatedAt,
			LastUsedAt: row.LastUsedAt,
		}
	}
	return tokens, nil
}

func (s *Store) RevokeToken(ctx context.Context, tenantID, id string) error {
	res, err := s.db.NewUpdate().Model((*apiToken)(nil)).
		Set("revoked_at = now()").
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Exec(ctx)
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
