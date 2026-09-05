// Package postgres is the PostgreSQL implementation of rbac.Store, built
// on bun (github.com/uptrace/bun) — see internal/db.Migrate's
// permissions/roles/role_permissions tables.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// Store implements rbac.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

type dbRole struct {
	bun.BaseModel `bun:"table:roles,alias:r"`

	ID          string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID    *string   `bun:"tenant_id"`
	Name        string    `bun:"name,notnull"`
	Description string    `bun:"description,notnull"`
	IsSystem    bool      `bun:"is_system,notnull"`
	CreatedAt   time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt   time.Time `bun:"updated_at,notnull,default:now()"`
}

func (r dbRole) toDomain() rbac.Role {
	return rbac.Role{
		ID:          r.ID,
		TenantID:    r.TenantID,
		Name:        r.Name,
		Description: r.Description,
		IsSystem:    r.IsSystem,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func (s *Store) GetSystemRoleByName(ctx context.Context, name string) (rbac.Role, error) {
	row := new(dbRole)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id IS NULL").
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rbac.Role{}, rbac.ErrNotFound
	}
	if err != nil {
		return rbac.Role{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	var keys []string
	if err := s.db.NewSelect().
		Table("role_permissions").
		Column("permission_key").
		Where("role_id = ?", roleID).
		Scan(ctx, &keys); err != nil {
		return nil, err
	}
	perms := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		perms[k] = struct{}{}
	}
	return perms, nil
}

var _ rbac.Store = (*Store)(nil)
