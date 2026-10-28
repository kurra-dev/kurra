// Package postgres is the PostgreSQL implementation of rbac.Store, built
// on bun (github.com/uptrace/bun) — see internal/db.Migrate's
// permissions/roles/role_permissions tables.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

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

type dbPermission struct {
	bun.BaseModel `bun:"table:permissions,alias:p"`

	Key         string `bun:"key,pk"`
	Description string `bun:"description,notnull"`
	VerbClass   string `bun:"verb_class,notnull"`
	Scope       string `bun:"scope,notnull"`
}

type dbRolePermission struct {
	bun.BaseModel `bun:"table:role_permissions,alias:rp"`

	RoleID        string `bun:"role_id,pk"`
	PermissionKey string `bun:"permission_key,pk"`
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

// ResolveRoleForTenant resolves name against tenantID's own custom roles
// first, falling back to the system roles — see rbac.Store's doc. Custom
// takes precedence on a name collision (CreateRole/UpdateRole already
// refuse to create one, but nothing in the schema itself prevents it —
// see those methods' doc) since a tenant explicitly chose that name for
// their own role.
func (s *Store) ResolveRoleForTenant(ctx context.Context, tenantID, name string) (rbac.Role, error) {
	row := new(dbRole)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("name = ?", name).
		Scan(ctx)
	if err == nil {
		return row.toDomain(), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return rbac.Role{}, err
	}
	return s.GetSystemRoleByName(ctx, name)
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

func (s *Store) ListPermissions(ctx context.Context) ([]rbac.PermissionInfo, error) {
	var rows []dbPermission
	if err := s.db.NewSelect().Model(&rows).Order("key").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rbac.PermissionInfo, len(rows))
	for i, r := range rows {
		out[i] = rbac.NewPermissionInfo(r.Key, r.Description, rbac.VerbClass(r.VerbClass), rbac.Scope(r.Scope))
	}
	return out, nil
}

func (s *Store) ListRoles(ctx context.Context, tenantID string) ([]rbac.Role, error) {
	var rows []dbRole
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id IS NULL OR tenant_id = ?", tenantID).
		Order("is_system DESC", "name").
		Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rbac.Role, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// RoleUsageCounts counts memberships and tokens per role for tenantID in a
// single grouped query.
func (s *Store) RoleUsageCounts(ctx context.Context, tenantID string) (map[string]rbac.RoleUsage, error) {
	var rows []struct {
		RoleID  string `bun:"role_id"`
		Members int    `bun:"members"`
		Tokens  int    `bun:"tokens"`
	}
	err := s.db.NewRaw(`SELECT role_id::text AS role_id, SUM(m)::int AS members, SUM(t)::int AS tokens
FROM (
  SELECT role_id, 1 AS m, 0 AS t FROM memberships WHERE tenant_id = ? AND role_id IS NOT NULL
  UNION ALL
  SELECT role_id, 0 AS m, 1 AS t FROM api_tokens WHERE tenant_id = ? AND role_id IS NOT NULL
) u GROUP BY role_id`, tenantID, tenantID).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]rbac.RoleUsage, len(rows))
	for _, r := range rows {
		out[r.RoleID] = rbac.RoleUsage{Members: r.Members, Tokens: r.Tokens}
	}
	return out, nil
}

func (s *Store) GetRole(ctx context.Context, id string) (rbac.Role, error) {
	// An id that is not a UUID names no role, the same as one nothing has.
	if _, err := uuid.Parse(id); err != nil {
		return rbac.Role{}, rbac.ErrNotFound
	}
	row := new(dbRole)
	err := s.db.NewSelect().Model(row).Where("id = ?", id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rbac.Role{}, rbac.ErrNotFound
	}
	if err != nil {
		return rbac.Role{}, err
	}
	return row.toDomain(), nil
}

// CreateRole inserts a new custom role and its permission bundle in one
// transaction — a partially-created role (row present, no permissions, or
// vice versa) must never be observable. See rbac.Store's doc for the
// error-translation contract.
func (s *Store) CreateRole(ctx context.Context, tenantID, name, description string, permissionKeys []string) (rbac.Role, error) {
	if slices.ContainsFunc(permissionKeys, rbac.IsOrgScoped) {
		return rbac.Role{}, rbac.ErrOrgScopedPermission
	}

	var out rbac.Role
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Explicit collision check against the system roles: the
		// roles_name_key unique index scopes uniqueness per
		// COALESCE(tenant_id, zero-uuid), so a tenant's custom role and a
		// system role of the same name don't collide at the DB level —
		// checked here instead, so ResolveRoleForTenant's "which one did
		// they mean" ambiguity (see its doc) never actually arises for a
		// role created through this API.
		exists, err := nameTaken(ctx, tx, tenantID, "", name)
		if err != nil {
			return err
		}
		if exists {
			return rbac.ErrDuplicateName
		}

		row := &dbRole{TenantID: &tenantID, Name: name, Description: description, IsSystem: false}
		if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return rbac.ErrDuplicateName
			}
			return err
		}

		if len(permissionKeys) > 0 {
			bundle := make([]dbRolePermission, len(permissionKeys))
			for i, key := range permissionKeys {
				bundle[i] = dbRolePermission{RoleID: row.ID, PermissionKey: key}
			}
			if _, err := tx.NewInsert().Model(&bundle).Exec(ctx); err != nil {
				if isForeignKeyViolation(err) {
					return rbac.ErrInvalidPermissionKey
				}
				return err
			}
		}

		out = row.toDomain()
		return nil
	})
	if err != nil {
		return rbac.Role{}, err
	}
	return out, nil
}

// UpdateRole replaces name, description, and the full permission bundle
// in one transaction (PUT semantics, not a merge — see rbac.Store's doc).
func (s *Store) UpdateRole(ctx context.Context, id, name, description string, permissionKeys []string) (rbac.Role, error) {
	if slices.ContainsFunc(permissionKeys, rbac.IsOrgScoped) {
		return rbac.Role{}, rbac.ErrOrgScopedPermission
	}
	if _, err := uuid.Parse(id); err != nil {
		return rbac.Role{}, rbac.ErrNotFound
	}

	var out rbac.Role
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		existing := new(dbRole)
		err := tx.NewSelect().Model(existing).Where("id = ?", id).Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return rbac.ErrNotFound
		}
		if err != nil {
			return err
		}
		if existing.IsSystem {
			return rbac.ErrImmutable
		}

		if name != existing.Name {
			tenantID := ""
			if existing.TenantID != nil {
				tenantID = *existing.TenantID
			}
			exists, err := nameTaken(ctx, tx, tenantID, id, name)
			if err != nil {
				return err
			}
			if exists {
				return rbac.ErrDuplicateName
			}
		}

		row := &dbRole{ID: id, Name: name, Description: description, UpdatedAt: time.Now()}
		if _, err := tx.NewUpdate().Model(row).
			Column("name", "description", "updated_at").
			WherePK().Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return rbac.ErrDuplicateName
			}
			return err
		}

		if _, err := tx.NewDelete().Model((*dbRolePermission)(nil)).Where("role_id = ?", id).Exec(ctx); err != nil {
			return err
		}
		if len(permissionKeys) > 0 {
			bundle := make([]dbRolePermission, len(permissionKeys))
			for i, key := range permissionKeys {
				bundle[i] = dbRolePermission{RoleID: id, PermissionKey: key}
			}
			if _, err := tx.NewInsert().Model(&bundle).Exec(ctx); err != nil {
				if isForeignKeyViolation(err) {
					return rbac.ErrInvalidPermissionKey
				}
				return err
			}
		}

		out = row.toDomain()
		out.TenantID = existing.TenantID
		out.IsSystem = existing.IsSystem
		out.CreatedAt = existing.CreatedAt
		return nil
	})
	if err != nil {
		return rbac.Role{}, err
	}
	return out, nil
}

// DeleteRole deletes a custom role. role_permissions rows cascade
// (ON DELETE CASCADE); a membership/token still holding this role_id
// blocks the delete instead (ON DELETE RESTRICT) — that
// foreign_key_violation is translated to rbac.ErrRoleInUse.
func (s *Store) DeleteRole(ctx context.Context, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return rbac.ErrNotFound
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		existing := new(dbRole)
		err := tx.NewSelect().Model(existing).Where("id = ?", id).Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return rbac.ErrNotFound
		}
		if err != nil {
			return err
		}
		if existing.IsSystem {
			return rbac.ErrImmutable
		}

		_, err = tx.NewDelete().Model((*dbRole)(nil)).Where("id = ?", id).Exec(ctx)
		if err != nil {
			if isForeignKeyViolation(err) {
				return rbac.ErrRoleInUse
			}
			return err
		}
		return nil
	})
}

// nameTaken reports whether name (case-insensitively) is already a system
// role or another custom role of tenantID (excludeID is the role being
// renamed, "" on create). The roles_name_key index is case-sensitive, so
// this is what enforces the case-insensitive rule.
func nameTaken(ctx context.Context, tx bun.Tx, tenantID, excludeID, name string) (bool, error) {
	q := tx.NewSelect().Model((*dbRole)(nil)).
		Where("lower(name) = lower(?)", name).
		Where("(tenant_id IS NULL OR tenant_id = ?)", tenantID)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	return q.Exists(ctx)
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505) — mirrors internal/upstream/postgres's helper of the
// same name/shape.
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

// isForeignKeyViolation reports whether err is a Postgres
// foreign-key-violation (SQLSTATE 23503) — covers both DeleteRole's
// role_id-still-referenced case and CreateRole/UpdateRole's
// unknown-permission-key case.
func isForeignKeyViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23503"
}

var _ rbac.Store = (*Store)(nil)
