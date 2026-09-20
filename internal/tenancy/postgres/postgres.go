// Package postgres is the PostgreSQL implementation of tenancy.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements tenancy.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db   *bun.DB
	rbac rbac.Store
}

// New wraps an already-connected, already-migrated database. rbacStore
// resolves a `role` request field to a role_id — a system role, or
// (Phase 4) one of tenantID's own custom roles — see
// rbac.Store.ResolveRoleForTenant's doc.
func New(database *bun.DB, rbacStore rbac.Store) *Store {
	return &Store{db: database, rbac: rbacStore}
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
	err := s.db.NewSelect().Model(row).Where("id = ? AND deleted_at IS NULL", id).Scan(ctx)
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
	err := s.db.NewSelect().Model(row).Where("slug = ? AND deleted_at IS NULL", slug).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) CountTenants(ctx context.Context) (int, error) {
	return s.db.NewSelect().Model((*dbTenant)(nil)).Where("deleted_at IS NULL").Count(ctx)
}

func (s *Store) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	return s.db.NewSelect().Model((*dbTenant)(nil)).
		Where("organization_id = ? AND deleted_at IS NULL", organizationID).
		Count(ctx)
}

// ListTenantsForOrg returns every live tenant in organizationID — no
// email/membership join, unlike ListSwitchableTenants above —
// keyset-paginated by (name, id), id as the tiebreaker since name isn't
// guaranteed unique across an organization's tenants.
func (s *Store) ListTenantsForOrg(ctx context.Context, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbTenant)(nil)).
		Where("organization_id = ? AND deleted_at IS NULL", organizationID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.TenantPage{}, fmt.Errorf("tenancy: %w", err)
		}
		q = q.Where("(name, id) > (?, ?)", fields[0], id)
	}

	var rows []dbTenant
	if err := q.OrderExpr("name ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.TenantPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.TenantPage{Records: make([]tenancy.Tenant, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
}

func (s *Store) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	_, err := s.db.NewUpdate().Model((*dbTenant)(nil)).
		Set("settings = ?", settings).
		Where("id = ? AND deleted_at IS NULL", id).
		Exec(ctx)
	return err
}

func (s *Store) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	row := &dbTenant{ID: id, Name: name}
	res, err := s.db.NewUpdate().Model(row).
		Column("name").
		Where("id = ? AND deleted_at IS NULL", id).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return tenancy.Tenant{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return row.toDomain(), nil
}

func (s *Store) DeleteTenant(ctx context.Context, id string) error {
	res, err := s.db.NewUpdate().Model((*dbTenant)(nil)).
		Set("deleted_at = now()").
		Where("id = ? AND deleted_at IS NULL", id).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

// ListSwitchableTenants is a single join, both tables owned by this
// package — see tenancy.Store's doc for the security posture (a
// caller's own email, not client-supplied, is the only thing this ever
// matches on). Keyset-paginates by (t.name, t.id) — id as the
// tiebreaker since name isn't guaranteed unique.
func (s *Store) ListSwitchableTenants(ctx context.Context, organizationID, email string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().
		Model((*dbTenant)(nil)).
		ColumnExpr("DISTINCT t.*").
		Join("JOIN users u ON u.tenant_id = t.id").
		Where("t.organization_id = ? AND u.email = ? AND t.deleted_at IS NULL", organizationID, email)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.TenantPage{}, fmt.Errorf("tenancy: %w", err)
		}
		q = q.Where("(t.name, t.id) > (?, ?)", fields[0], id)
	}

	var rows []dbTenant
	if err := q.OrderExpr("t.name ASC, t.id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.TenantPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.TenantPage{Records: make([]tenancy.Tenant, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
}

// ListTenantsForUserInOrg mirrors ListSwitchableTenants' shape, joined by
// membership instead of matching email — see tenancy.Store's doc.
func (s *Store) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	if userID == "" {
		return tenancy.TenantPage{}, nil
	}
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().
		Model((*dbTenant)(nil)).
		ColumnExpr("DISTINCT t.*").
		Join("JOIN memberships m ON m.tenant_id = t.id").
		Where("t.organization_id = ? AND m.user_id = ? AND t.deleted_at IS NULL", organizationID, userID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.TenantPage{}, fmt.Errorf("tenancy: %w", err)
		}
		q = q.Where("(t.name, t.id) > (?, ?)", fields[0], id)
	}

	var rows []dbTenant
	if err := q.OrderExpr("t.name ASC, t.id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.TenantPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.TenantPage{Records: make([]tenancy.Tenant, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
}

// ListOrganizationsForUser is implemented here rather than as a two-step
// lookup through org.Store to avoid an N+1 — one joined query across
// organizations/tenants/memberships, all already reachable from this
// package's *bun.DB (session.Store's Verify already does the same kind
// of live cross-table join for the same reason). Keyset-paginates by
// (o.name, o.id) — id as the tiebreaker since name isn't guaranteed
// unique across organizations.
func (s *Store) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	if userID == "" {
		return tenancy.OrganizationPage{}, nil
	}
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().
		Model((*dbOrganizationRef)(nil)).
		ColumnExpr("DISTINCT o.*").
		Join("JOIN tenants t ON t.organization_id = o.id AND t.deleted_at IS NULL").
		Join("JOIN memberships m ON m.tenant_id = t.id").
		Where("m.user_id = ? AND o.deleted_at IS NULL", userID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.OrganizationPage{}, fmt.Errorf("tenancy: %w", err)
		}
		q = q.Where("(o.name, o.id) > (?, ?)", fields[0], id)
	}

	var rows []dbOrganizationRef
	if err := q.OrderExpr("o.name ASC, o.id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.OrganizationPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.OrganizationPage{Records: make([]org.Organization, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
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

func (s *Store) GetUserByEmail(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	row := new(dbUser)
	err := s.db.NewSelect().Model(row).Where("tenant_id = ? AND email = ?", tenantID, email).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.User{}, err
	}
	return row.toDomain(), nil
}

// ListUsers keyset-paginates by (created_at, id) — id as the tiebreaker
// since created_at alone isn't unique.
func (s *Store) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbUser)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.UserPage{}, fmt.Errorf("tenancy: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return tenancy.UserPage{}, fmt.Errorf("tenancy: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbUser
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.UserPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.UserPage{Records: make([]tenancy.User, len(rows)), HasMore: hasMore}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

// AddMembership upserts on (user_id, tenant_id) — see tenancy.Store's doc
// for why this has to be idempotent rather than erroring on a duplicate
// key: it's called both for a brand-new grant and for an existing user's
// role change.
func (s *Store) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	resolved, err := s.rbac.ResolveRoleForTenant(ctx, tenantID, string(role))
	if err != nil {
		return tenancy.Membership{}, fmt.Errorf("resolve role %q for tenant %q: %w", role, tenantID, err)
	}

	row := &dbMembership{UserID: userID, TenantID: tenantID, RoleID: resolved.ID}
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

// DeleteUser relies on the users/memberships/api_tokens FK constraints
// (see the core migration) to do the right thing on the rest of the
// row's data — no application-level cleanup needed here.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	res, err := s.db.NewDelete().Model((*dbUser)(nil)).Where("id = ?", id).Exec(ctx)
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

var _ tenancy.Store = (*Store)(nil)
