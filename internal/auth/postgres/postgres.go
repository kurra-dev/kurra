// Package postgres is the PostgreSQL implementation of auth.TokenStore,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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

func (s *Store) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		return auth.Token{}, err
	}

	roleID, err := systemRoleID(ctx, s.db, role)
	if err != nil {
		return auth.Token{}, err
	}

	row := &apiToken{
		TenantID:  tenantID,
		Name:      name,
		TokenHash: hash,
		RoleID:    roleID,
		CreatedBy: strPtr(createdBy),
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return auth.Token{}, err
	}

	return auth.Token{
		ID:        row.ID,
		TenantID:  row.TenantID,
		Name:      row.Name,
		Role:      role, // the validated input, not a re-read of the row
		Plaintext: plaintext,
		CreatedAt: row.CreatedAt,
	}, nil
}

// roleNameByID resolves roleID's name in the roles table — the display
// name for a token, sourced from the role_id join rather than a stored
// enum value (see the RBAC model review's Phase 3 task
// step 5: VerifyToken/ListTokens's role display must come from here). A
// role_id the roles table doesn't recognize (shouldn't happen — the FK
// constraint prevents it) is an error, not a silent "" — unlike
// pre-cutover, there's no enum column left to fall back to.
func roleNameByID(ctx context.Context, database *bun.DB, roleID string) (tenancy.Role, error) {
	var name string
	err := database.NewSelect().Table("roles").Column("name").Where("id = ?", roleID).Scan(ctx, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("role_id %q: %w", roleID, sql.ErrNoRows)
	}
	if err != nil {
		return "", err
	}
	return tenancy.Role(name), nil
}

// systemRoleID resolves role's id in the roles table (tenant_id IS NULL
// — see the RBAC model review) so CreateToken can
// populate api_tokens.role_id on every new row. role_id is NOT NULL
// since Phase 3's cutover migration, so a role name the roles table
// doesn't recognize (shouldn't happen — validateRoleName already checked
// it) fails the create outright rather than leaving a null.
func systemRoleID(ctx context.Context, database *bun.DB, role tenancy.Role) (string, error) {
	var id string
	err := database.NewSelect().Table("roles").Column("id").
		Where("tenant_id IS NULL").
		Where("name = ?", string(role)).
		Scan(ctx, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("unknown system role %q", role)
	}
	if err != nil {
		return "", err
	}
	return id, nil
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

	// Display role name, sourced from role_id — see roleNameByID's doc.
	roleName, err := roleNameByID(ctx, s.db, row.RoleID)
	if err != nil {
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
		UserID:         strVal(row.CreatedBy),
		Role:           roleName,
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
	// Display role name per row, sourced from role_id — see
	// roleNameByID's doc. Cached per role_id: a tenant's tokens mostly
	// share one of the five system roles, so this avoids re-querying
	// roles once per token.
	roleNames := make(map[string]tenancy.Role, len(rows))
	tokens := make([]auth.Token, len(rows))
	for i, row := range rows {
		roleName, ok := roleNames[row.RoleID]
		if !ok {
			roleName, err = roleNameByID(ctx, s.db, row.RoleID)
			if err != nil {
				return nil, err
			}
			roleNames[row.RoleID] = roleName
		}
		tokens[i] = auth.Token{
			ID:         row.ID,
			TenantID:   row.TenantID,
			Name:       row.Name,
			Role:       roleName,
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
