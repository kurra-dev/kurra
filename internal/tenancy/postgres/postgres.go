// Package postgres is the PostgreSQL implementation of tenancy.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements tenancy.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	row := &dbTenant{OrganizationID: organizationID, Name: name, Slug: slug}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	row := new(dbTenant)
	err := s.db.NewSelect().Model(row).Where("id = ?", id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	row := new(dbTenant)
	err := s.db.NewSelect().Model(row).Where("slug = ?", slug).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) CountTenants(ctx context.Context) (int, error) {
	return s.db.NewSelect().Model((*dbTenant)(nil)).Count(ctx)
}

func (s *Store) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	return s.db.NewSelect().Model((*dbTenant)(nil)).Where("organization_id = ?", organizationID).Count(ctx)
}

func (s *Store) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	_, err := s.db.NewUpdate().Model((*dbTenant)(nil)).
		Set("settings = ?", settings).
		Where("id = ?", id).
		Exec(ctx)
	return err
}

func (s *Store) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	row := &dbUser{TenantID: tenantID, Email: email}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return tenancy.User{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	row := new(dbUser)
	err := s.db.NewSelect().Model(row).Where("id = ?", id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.User{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListUsers(ctx context.Context, tenantID string) ([]tenancy.User, error) {
	var rows []dbUser
	if err := s.db.NewSelect().Model(&rows).Where("tenant_id = ?", tenantID).Order("created_at ASC").Scan(ctx); err != nil {
		return nil, err
	}
	users := make([]tenancy.User, len(rows))
	for i, row := range rows {
		users[i] = row.toDomain()
	}
	return users, nil
}

// AddMembership upserts on (user_id, tenant_id) — see tenancy.Store's doc
// for why this has to be idempotent rather than erroring on a duplicate
// key: it's called both for a brand-new grant and for an existing user's
// role change.
func (s *Store) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	roleID, err := systemRoleID(ctx, s.db, role)
	if err != nil {
		return tenancy.Membership{}, err
	}

	row := &dbMembership{UserID: userID, TenantID: tenantID, RoleID: roleID}
	_, err = s.db.NewInsert().Model(row).
		On("CONFLICT (user_id, tenant_id) DO UPDATE").
		Set("role_id = EXCLUDED.role_id").
		Returning("*").
		Exec(ctx)
	if err != nil {
		return tenancy.Membership{}, err
	}
	m := row.toDomain()
	m.Role = role // the validated input, not a re-read of the row
	return m, nil
}

// roleNameByID resolves roleID's name in the roles table — the display
// name for a membership, sourced from the role_id join rather than a
// stored enum value (see the RBAC model review's Phase
// 3 task step 5: GetMembership/ListUsers's role display must come from
// here). A role_id the roles table doesn't recognize (shouldn't happen —
// the FK constraint prevents it) is an error, not a silent "" — unlike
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
// — see the RBAC model review) so AddMembership can
// populate memberships.role_id on every insert/update. role_id is NOT
// NULL since Phase 3's cutover migration, so a role name the roles table
// doesn't recognize (shouldn't happen — validateRoleName already checked
// it) fails the write outright rather than leaving a null.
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

func (s *Store) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	row := new(dbMembership)
	err := s.db.NewSelect().Model(row).
		Where("user_id = ?", userID).
		Where("tenant_id = ?", tenantID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Membership{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Membership{}, err
	}
	roleName, err := roleNameByID(ctx, s.db, row.RoleID)
	if err != nil {
		return tenancy.Membership{}, err
	}
	m := row.toDomain()
	m.Role = roleName
	return m, nil
}

var _ tenancy.Store = (*Store)(nil)
