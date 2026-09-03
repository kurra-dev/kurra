// Package postgres is the PostgreSQL implementation of tenancy.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"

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

func (s *Store) CreateProject(ctx context.Context, tenantID, name, slug string) (tenancy.Project, error) {
	row := &dbProject{TenantID: tenantID, Name: name, Slug: slug}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return tenancy.Project{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetProject(ctx context.Context, id string) (tenancy.Project, error) {
	row := new(dbProject)
	err := s.db.NewSelect().Model(row).Where("id = ?", id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Project{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Project{}, err
	}
	return row.toDomain(), nil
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
	row := &dbMembership{UserID: userID, TenantID: tenantID, Role: role}
	_, err := s.db.NewInsert().Model(row).
		On("CONFLICT (user_id, tenant_id) DO UPDATE").
		Set("role = EXCLUDED.role").
		Returning("*").
		Exec(ctx)
	if err != nil {
		return tenancy.Membership{}, err
	}
	return row.toDomain(), nil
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
	return row.toDomain(), nil
}

var _ tenancy.Store = (*Store)(nil)
