// Package postgres is the PostgreSQL implementation of tenancy.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store implements tenancy.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db   *bun.DB
	rbac rbac.Store

	// ssoOnce/hasSSO: whether the enterprise sso_identities table exists
	// in this database, checked on first use by ListMembers.
	ssoOnce sync.Once
	hasSSO  bool
}

// New wraps an already-connected, already-migrated database. rbacStore
// resolves a `role` request field to a role_id — a system role, or one
// of tenantID's own custom roles — see
// rbac.Store.ResolveRoleForTenant's doc.
func New(database *bun.DB, rbacStore rbac.Store) *Store {
	return &Store{db: database, rbac: rbacStore}
}

func (s *Store) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	return insertTenant(ctx, s.db, organizationID, name, slug)
}

func (s *Store) CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, limits tenancy.TenantLimits) (tenancy.Tenant, error) {
	var out tenancy.Tenant
	err := planlimit.InsertAll(ctx, s.db, tenantClaims(organizationID, limits),
		func(ctx context.Context, tx bun.Tx) error {
			var err error
			out, err = insertTenant(ctx, tx, organizationID, name, slug)
			return err
		})
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return out, nil
}

func insertTenant(ctx context.Context, idb bun.IDB, organizationID, name, slug string) (tenancy.Tenant, error) {
	row := &dbTenant{OrganizationID: organizationID, Name: name, Slug: slug}
	if _, err := idb.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return tenancy.Tenant{}, tenancy.ErrSlugTaken
		}
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

// tenantClaims are the ceilings a tenant create or restore must fit, in lock
// order.
func tenantClaims(organizationID string, limits tenancy.TenantLimits) []planlimit.Counted {
	return []planlimit.Counted{
		{
			Claim: planlimit.Claim{Resource: planlimit.DeploymentTenants, Scope: planlimit.DeploymentScope, Limit: limits.Deployment},
			Count: countDeploymentTenants,
		},
		{
			Claim: planlimit.Claim{Resource: planlimit.Tenants, Scope: organizationID, Limit: limits.Organization},
			Count: func(ctx context.Context, q bun.IDB) (int, error) { return countLiveTenants(ctx, q, organizationID) },
		},
	}
}

// countDeploymentTenants counts the live tenants of every organization.
func countDeploymentTenants(ctx context.Context, q bun.IDB) (int, error) {
	return q.NewSelect().Model((*dbTenant)(nil)).Where("deleted_at IS NULL").Count(ctx)
}

// countLiveTenants is the count the tenant ceiling applies to; restore
// changes exactly this predicate, so it takes the same lock.
func countLiveTenants(ctx context.Context, q bun.IDB, organizationID string) (int, error) {
	return q.NewSelect().Model((*dbTenant)(nil)).
		Where("organization_id = ? AND deleted_at IS NULL", organizationID).
		Count(ctx)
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
	return countLiveTenants(ctx, s.db, organizationID)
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

// ListTenantsForUserInOrg joins tenants to memberships by userID — see
// tenancy.Store's doc.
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

// dbOrgMemberRow scans ListOrgMembers' joined query — one row per
// (user, tenant) pair, grouped by email in Go afterward. RoleName is ""
// for a User row with no membership yet (LEFT JOINed), same convention
// as roleNameByID/tenantUserResponse.
type dbOrgMemberRow struct {
	Email      string `bun:"email"`
	UserID     string `bun:"user_id"`
	TenantID   string `bun:"tenant_id"`
	TenantName string `bun:"tenant_name"`
	RoleName   string `bun:"role_name"`
}

// ListOrgMembers scopes directly on users.organization_id — a User row is
// organization-scoped now, not reached through a home tenant — LEFT
// JOINed out through memberships/tenants/roles so a User row with no
// membership anywhere yet still appears (tenant_id/tenant_name/role_name
// all ""), and rows lacking a live tenant are dropped in Go below rather
// than in SQL. Grouped into one OrgMember per distinct email after the
// scan (there's at most one User row per email within one organization,
// so this is really "one OrgMember per row", but kept as a grouping loop
// in case a future identity-linking feature ever changes that), since
// Go-side grouping is simpler than a JSON/array_agg round-trip for what's
// always a small (org headcount) result set.
func (s *Store) ListOrgMembers(ctx context.Context, organizationID string) ([]tenancy.OrgMember, error) {
	var rows []dbOrgMemberRow
	err := s.db.NewSelect().
		Model((*dbUser)(nil)).
		ColumnExpr("u.email AS email, u.id AS user_id, COALESCE(t.id::text, '') AS tenant_id, COALESCE(t.name, '') AS tenant_name, COALESCE(r.name, '') AS role_name").
		Join("LEFT JOIN memberships m ON m.user_id = u.id").
		Join("LEFT JOIN tenants t ON t.id = m.tenant_id AND t.deleted_at IS NULL").
		Join("LEFT JOIN roles r ON r.id = m.role_id").
		Where("u.organization_id = ?", organizationID).
		OrderExpr("u.email ASC, t.name ASC").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}

	members := make([]tenancy.OrgMember, 0, len(rows))
	indexByEmail := make(map[string]int, len(rows))
	for _, row := range rows {
		i, ok := indexByEmail[row.Email]
		if !ok {
			i = len(members)
			indexByEmail[row.Email] = i
			members = append(members, tenancy.OrgMember{Email: row.Email, Tenants: []tenancy.OrgMemberTenant{}})
		}
		if row.TenantID == "" {
			// No live membership anywhere yet — surfaced as a member with
			// zero tenants rather than dropped, so the org member picker
			// still shows them.
			continue
		}
		members[i].Tenants = append(members[i].Tenants, tenancy.OrgMemberTenant{
			TenantID:   row.TenantID,
			TenantName: row.TenantName,
			UserID:     row.UserID,
			Role:       tenancy.Role(row.RoleName),
		})
	}
	return members, nil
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

func (s *Store) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	if strings.TrimSpace(email) == "" {
		return tenancy.User{}, tenancy.ErrEmailRequired
	}
	row := &dbUser{OrganizationID: organizationID, Email: email}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return tenancy.User{}, userWriteError(err)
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

// GetUserByEmail matches email the way AddMember does, ignoring case and
// taking the oldest row, so a check made on the user this returns is about
// the same user a join by that email then reuses.
func (s *Store) GetUserByEmail(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	row := new(dbUser)
	err := s.db.NewSelect().Model(row).
		Where("organization_id = ? AND lower(email) = lower(?)", organizationID, email).
		OrderExpr("created_at ASC").Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.User{}, err
	}
	return row.toDomain(), nil
}

// ListUsers lists tenantID's Users through their memberships — a User row
// no longer carries a tenant_id of its own (see tenancy.User's doc) —
// keyset-paginated by (created_at, id), id as the tiebreaker since
// created_at alone isn't unique. The (user_id, tenant_id) primary key on
// memberships means this join can't produce duplicate rows.
func (s *Store) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().
		Model((*dbUser)(nil)).
		ColumnExpr("u.*, r.name AS role_name").
		Join("JOIN memberships m ON m.user_id = u.id").
		Join("JOIN roles r ON r.id = m.role_id").
		Where("m.tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.UserPage{}, fmt.Errorf("tenancy: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return tenancy.UserPage{}, fmt.Errorf("tenancy: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(u.created_at, u.id) > (?, ?)", createdAt, id)
	}

	var rows []dbUserWithRole
	if err := q.OrderExpr("u.created_at ASC, u.id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return tenancy.UserPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := tenancy.UserPage{
		Records: make([]tenancy.User, len(rows)),
		Roles:   make(map[string]tenancy.Role, len(rows)),
		HasMore: hasMore,
	}
	for i, row := range rows {
		page.Records[i] = row.toDomain()
		page.Roles[row.ID] = tenancy.Role(row.RoleName)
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
// stored enum value; GetMembership/ListUsers's role display comes from
// here. A role_id the roles table doesn't recognize (shouldn't happen —
// the FK constraint prevents it) is an error, not a silent "": there's no
// enum column to fall back to.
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

func (s *Store) RemoveMembership(ctx context.Context, userID, tenantID string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewDelete().Model((*dbMembership)(nil)).
			Where("user_id = ?", userID).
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
		for _, stmt := range []string{
			"UPDATE sessions SET revoked_at = now() WHERE user_id = ? AND tenant_id = ? AND revoked_at IS NULL",
			"UPDATE api_tokens SET revoked_at = now() WHERE created_by = ? AND tenant_id = ? AND revoked_at IS NULL",
		} {
			if _, err := tx.NewRaw(stmt, userID, tenantID).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteUser keeps the row of a user who holds an organization membership
// (see deleteUserWithoutOrgRole) and reports success.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var exists bool
		if err := tx.NewRaw("SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)", id).Scan(ctx, &exists); err != nil {
			return err
		}
		if !exists {
			return tenancy.ErrNotFound
		}
		_, err := deleteUserWithoutOrgRole(ctx, tx, id)
		return err
	})
}

// CreateInvite resolves role the same way AddMembership does
// (rbac.Store.ResolveRoleForTenant) rather than storing a plain role
// name — see dbPendingInvite's doc. isUniqueViolation on the insert
// means pending_invites_tenant_login_pending_idx already has a live row
// for this (tenant_id, lower(github_login)) pair.
func (s *Store) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	resolved, err := s.resolveInviteRole(ctx, tenantID, role)
	if err != nil {
		return tenancy.Invite{}, err
	}
	return insertInviteRow(ctx, s.db, tenantID, githubLogin, role, resolved, invitedBy, tenancy.NewInviteSpec(opts))
}

// resolveInviteRole uses the store's own connections, so it runs before a
// transaction opens, never inside one.
func (s *Store) resolveInviteRole(ctx context.Context, tenantID string, role tenancy.Role) (rbac.Role, error) {
	resolved, err := s.rbac.ResolveRoleForTenant(ctx, tenantID, string(role))
	if err != nil {
		return rbac.Role{}, fmt.Errorf("resolve role %q for tenant %q: %w", role, tenantID, err)
	}
	return resolved, nil
}

// insertInviteRow is the insert half of CreateInvite on any db handle, so
// CreateInviteWithinLimit can run it inside its transaction.
func insertInviteRow(ctx context.Context, idb bun.IDB, tenantID, githubLogin string, role tenancy.Role, resolved rbac.Role, invitedBy string, spec tenancy.InviteSpec) (tenancy.Invite, error) {
	row := &dbPendingInvite{
		TenantID:     tenantID,
		GitHubLogin:  strings.ToLower(githubLogin),
		GitHubUserID: spec.GitHubUserID,
		RoleID:       resolved.ID,
		ExpiresAt:    time.Now().Add(tenancy.DefaultInviteExpiry),
	}
	if invitedBy != "" {
		row.InvitedBy = &invitedBy
	}
	if _, err := idb.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return tenancy.Invite{}, tenancy.ErrInviteAlreadyPending
		}
		return tenancy.Invite{}, err
	}
	inv := row.toDomain()
	inv.Role = role // the validated input, not a re-read of the row
	return inv, nil
}

// ListInvites returns tenantID's live pending invites, newest first.
func (s *Store) ListInvites(ctx context.Context, tenantID string) ([]tenancy.Invite, error) {
	var rows []dbPendingInvite
	err := s.db.NewSelect().Model(&rows).
		ColumnExpr("pi.*").
		ColumnExpr("iu.email AS invited_by_email").
		Join("LEFT JOIN users iu ON iu.id = pi.invited_by").
		Where("pi.tenant_id = ? AND pi.consumed_at IS NULL", tenantID).
		OrderExpr("pi.created_at DESC, pi.id ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}

	invites := make([]tenancy.Invite, len(rows))
	for i, row := range rows {
		roleName, err := roleNameByID(ctx, s.db, row.RoleID)
		if err != nil {
			return nil, err
		}
		inv := row.toDomain()
		inv.Role = roleName
		invites[i] = inv
	}
	return invites, nil
}

// RevokeInvite deletes the row outright — see tenancy.Store.RevokeInvite's
// doc for why this doesn't reuse consumed_at. A consumed row is left alone:
// the accept it records already happened.
func (s *Store) RevokeInvite(ctx context.Context, tenantID, inviteID string) error {
	res, err := s.db.NewDelete().Model((*dbPendingInvite)(nil)).
		Where("id = ? AND tenant_id = ? AND consumed_at IS NULL", inviteID, tenantID).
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

// FindPendingInviteByLogin matches case-insensitively (github_login is
// stored lower-cased by CreateInvite, but lower() here too in case that
// ever changes) and filters expiry in the query itself — an expired
// invite is indistinguishable from "no invite" to every caller. Nothing
// scopes this to one tenant (the whole point is resolving a brand-new
// GitHub identity that doesn't belong anywhere yet), so more than one
// tenant can hold a live pending invite for the same login at once;
// oldest-created wins, deterministically, rather than leaving the
// choice to whatever order Postgres happens to return matching rows in.
func (s *Store) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	row := new(dbPendingInvite)
	err := s.db.NewSelect().Model(row).
		ColumnExpr("pi.*").
		ColumnExpr("iu.email AS invited_by_email").
		Join("LEFT JOIN users iu ON iu.id = pi.invited_by").
		Where("lower(pi.github_login) = lower(?) AND pi.consumed_at IS NULL AND pi.expires_at > now()", githubLogin).
		OrderExpr("pi.created_at ASC").
		Limit(1).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Invite{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Invite{}, err
	}
	roleName, err := roleNameByID(ctx, s.db, row.RoleID)
	if err != nil {
		return tenancy.Invite{}, err
	}
	inv := row.toDomain()
	inv.Role = roleName
	return inv, nil
}

// ListPendingInvitesByLogin is FindPendingInviteByLogin's whole result set:
// the same match and ordering, without the limit.
func (s *Store) ListPendingInvitesByLogin(ctx context.Context, githubLogin string) ([]tenancy.Invite, error) {
	var rows []dbPendingInvite
	err := s.db.NewSelect().Model(&rows).
		ColumnExpr("pi.*").
		ColumnExpr("iu.email AS invited_by_email").
		Join("LEFT JOIN users iu ON iu.id = pi.invited_by").
		Where("lower(pi.github_login) = lower(?) AND pi.consumed_at IS NULL AND pi.expires_at > now()", githubLogin).
		OrderExpr("pi.created_at ASC, pi.id ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	invites := make([]tenancy.Invite, len(rows))
	for i, row := range rows {
		roleName, err := roleNameByID(ctx, s.db, row.RoleID)
		if err != nil {
			return nil, err
		}
		inv := row.toDomain()
		inv.Role = roleName
		invites[i] = inv
	}
	return invites, nil
}

// ConsumeInvite only updates a row still live — RowsAffected == 0 covers
// "doesn't exist", "already consumed" and "expired" as ErrNotFound, same
// posture as RevokeInvite. It is the single-winner gate of an accept.
func (s *Store) ConsumeInvite(ctx context.Context, inviteID string) error {
	res, err := s.db.NewUpdate().Model((*dbPendingInvite)(nil)).
		Set("consumed_at = now()").
		Where("id = ? AND consumed_at IS NULL AND expires_at > now()", inviteID).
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

// RestoreInvite clears consumed_at on a consumed row.
func (s *Store) RestoreInvite(ctx context.Context, inviteID string) error {
	res, err := s.db.NewUpdate().Model((*dbPendingInvite)(nil)).
		Set("consumed_at = NULL").
		Where("id = ? AND consumed_at IS NOT NULL", inviteID).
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

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505) — same helper as internal/upstream/postgres's.
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

// userWriteError names a users insert that lost to another of the same email.
func userWriteError(err error) error {
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %w", tenancy.ErrUserExists, err)
	}
	return err
}

var _ tenancy.Store = (*Store)(nil)
var _ tenancy.PendingInviteLister = (*Store)(nil)
var _ tenancy.InviteRestorer = (*Store)(nil)
var _ tenancy.OrgTenantStore = (*Store)(nil)
