// Package postgres is the PostgreSQL implementation of tenancy.Store.
package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

// Store implements tenancy.Store against a *sql.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *sql.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *sql.DB) *Store {
	return &Store{db: database}
}

func (s *Store) CreateTenant(ctx context.Context, name, slug string) (tenancy.Tenant, error) {
	var t tenancy.Tenant
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO tenants (name, slug) VALUES ($1, $2)
		RETURNING id, name, slug, created_at
	`, name, slug).Scan(&t.ID, &t.Name, &t.Slug, &t.CreatedAt)
	return t, err
}

func (s *Store) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	var t tenancy.Tenant
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, slug, created_at FROM tenants WHERE id = $1
	`, id).Scan(&t.ID, &t.Name, &t.Slug, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, err
}

func (s *Store) CountTenants(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM tenants`).Scan(&n)
	return n, err
}

func (s *Store) CreateProject(ctx context.Context, tenantID, name, slug string) (tenancy.Project, error) {
	var p tenancy.Project
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO projects (tenant_id, name, slug) VALUES ($1, $2, $3)
		RETURNING id, tenant_id, name, slug, created_at
	`, tenantID, name, slug).Scan(&p.ID, &p.TenantID, &p.Name, &p.Slug, &p.CreatedAt)
	return p, err
}

func (s *Store) GetProject(ctx context.Context, id string) (tenancy.Project, error) {
	var p tenancy.Project
	err := s.db.QueryRowContext(ctx, `
		SELECT id, tenant_id, name, slug, created_at FROM projects WHERE id = $1
	`, id).Scan(&p.ID, &p.TenantID, &p.Name, &p.Slug, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Project{}, tenancy.ErrNotFound
	}
	return p, err
}

func (s *Store) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	var u tenancy.User
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO users (tenant_id, email) VALUES ($1, $2)
		RETURNING id, tenant_id, email, created_at
	`, tenantID, email).Scan(&u.ID, &u.TenantID, &u.Email, &u.CreatedAt)
	return u, err
}

func (s *Store) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	var m tenancy.Membership
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO memberships (user_id, tenant_id, role) VALUES ($1, $2, $3::membership_role)
		RETURNING user_id, tenant_id, role, created_at
	`, userID, tenantID, role).Scan(&m.UserID, &m.TenantID, &m.Role, &m.CreatedAt)
	return m, err
}

func (s *Store) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	var m tenancy.Membership
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, tenant_id, role, created_at FROM memberships
		WHERE user_id = $1 AND tenant_id = $2
	`, userID, tenantID).Scan(&m.UserID, &m.TenantID, &m.Role, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Membership{}, tenancy.ErrNotFound
	}
	return m, err
}

var _ tenancy.Store = (*Store)(nil)
