package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	orgaccesspg "github.com/kurra-dev/kurra/internal/orgaccess/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var _ tenancy.MemberStore = (*Store)(nil)

// memberRow is one row of the members query.
type memberRow struct {
	ID             string     `bun:"id"`
	OrganizationID string     `bun:"organization_id"`
	Email          string     `bun:"email"`
	EmailKey       string     `bun:"email_key"`
	CreatedAt      time.Time  `bun:"created_at"`
	Role           string     `bun:"role"`
	RoleID         string     `bun:"role_id"`
	SessionCount   int        `bun:"session_count"`
	TokenCount     int        `bun:"token_count"`
	LastLogin      *time.Time `bun:"last_login"`
	LastActiveAt   *time.Time `bun:"last_active_at"`
	Providers      []string   `bun:"providers,array"`
	DisplayName    *string    `bun:"display_name"`
	Login          *string    `bun:"login"`
}

func (r memberRow) toDomain() tenancy.Member {
	m := tenancy.Member{
		User:          tenancy.User{ID: r.ID, OrganizationID: r.OrganizationID, Email: r.Email, CreatedAt: r.CreatedAt},
		Role:          tenancy.Role(r.Role),
		RoleID:        r.RoleID,
		LastActiveAt:  r.LastActiveAt,
		LastLoginAt:   r.LastLogin,
		SessionCount:  r.SessionCount,
		TokenCount:    r.TokenCount,
		AuthProviders: r.Providers,
		Status:        tenancy.MemberStatusPending,
	}
	if m.AuthProviders == nil {
		m.AuthProviders = []string{}
	}
	if r.DisplayName != nil {
		m.DisplayName = *r.DisplayName
	}
	if r.Login != nil {
		m.Login = *r.Login
	}
	if len(m.AuthProviders) > 0 || r.LastActiveAt != nil || r.LastLogin != nil {
		m.Status = tenancy.MemberStatusActive
	}
	return m
}

// hasSSOIdentities reports whether the enterprise sso_identities table
// exists in this database (it is created by enterprise migrations only).
func (s *Store) hasSSOIdentities(ctx context.Context) bool {
	s.ssoOnce.Do(func() {
		var ok bool
		if err := s.db.NewRaw("SELECT to_regclass('sso_identities') IS NOT NULL").Scan(ctx, &ok); err == nil {
			s.hasSSO = ok
		}
	})
	return s.hasSSO
}

// membersBase is the shared CTE: one row per member of the tenant with
// session, token and identity figures from grouped joins. It takes the
// tenant id four times.
func membersBase(withSSO bool) string {
	sso := ""
	if withSSO {
		sso = " UNION ALL SELECT tenancy_user_id, 'sso', external_login, name FROM sso_identities"
	}
	return `WITH sess AS (
  SELECT user_id,
         MAX(last_seen_at) AS last_seen,
         MAX(created_at) AS last_login,
         COUNT(*) FILTER (WHERE revoked_at IS NULL AND expires_at > now()) AS live
  FROM sessions WHERE tenant_id = ? GROUP BY user_id
), tok AS (
  SELECT created_by AS user_id,
         MAX(last_used_at) AS last_used,
         COUNT(*) FILTER (WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())) AS live
  FROM api_tokens WHERE tenant_id = ? AND created_by IS NOT NULL GROUP BY created_by
), ident AS (
  SELECT i.user_id,
         array_agg(DISTINCT i.provider ORDER BY i.provider) AS providers,
         MAX(NULLIF(i.name, '')) AS display_name,
         MAX(NULLIF(i.login, '')) AS login
  FROM (
    SELECT tenancy_user_id AS user_id, 'github' AS provider, external_login AS login, name FROM github_identities` + sso + `
  ) i
  WHERE i.user_id IN (SELECT user_id FROM memberships WHERE tenant_id = ?)
  GROUP BY i.user_id
), base AS (
  SELECT u.id, u.organization_id, u.email, lower(u.email) AS email_key, u.created_at,
         r.name AS role, m.role_id,
         COALESCE(sess.live, 0) AS session_count,
         COALESCE(tok.live, 0) AS token_count,
         sess.last_login,
         GREATEST(sess.last_seen, tok.last_used) AS last_active_at,
         COALESCE(ident.providers, ARRAY[]::text[]) AS providers,
         ident.display_name, ident.login
  FROM memberships m
  JOIN users u ON u.id = m.user_id
  JOIN roles r ON r.id = m.role_id
  LEFT JOIN sess ON sess.user_id = u.id
  LEFT JOIN tok ON tok.user_id = u.id
  LEFT JOIN ident ON ident.user_id = u.id
  WHERE m.tenant_id = ?
)`
}

// memberFilterSQL renders the q/role/activity predicates over base.
func memberFilterSQL(f tenancy.MemberListFilter) (conds []string, args []any) {
	if q := strings.TrimSpace(f.Q); q != "" {
		conds = append(conds, "strpos(lower(email), lower(?)) > 0")
		args = append(args, q)
	}
	if len(f.Roles) > 0 {
		conds = append(conds, "role IN (?)")
		args = append(args, bun.List(f.Roles))
	}
	if len(f.Activity) > 0 {
		var ors []string
		for _, a := range f.Activity {
			switch a {
			case tenancy.ActivityActive30d:
				ors = append(ors, "last_active_at >= now() - interval '30 days'")
			case tenancy.ActivityInactive:
				ors = append(ors, "last_active_at < now() - interval '30 days'")
			case tenancy.ActivityNever:
				ors = append(ors, "last_active_at IS NULL")
			}
		}
		if len(ors) > 0 {
			conds = append(conds, "("+strings.Join(ors, " OR ")+")")
		}
	}
	return conds, args
}

func memberSortColumn(sort string) (string, bool) {
	switch sort {
	case tenancy.MemberSortEmail:
		return "email_key", true
	case tenancy.MemberSortRole:
		return "role", true
	case tenancy.MemberSortCreatedAt:
		return "created_at", true
	case tenancy.MemberSortLastActive:
		return "last_active_at", true
	}
	return "", false
}

func memberCursorValue(r memberRow, sort string) string {
	switch sort {
	case tenancy.MemberSortEmail:
		return r.EmailKey
	case tenancy.MemberSortRole:
		return r.Role
	case tenancy.MemberSortCreatedAt:
		return r.CreatedAt.UTC().Format(time.RFC3339Nano)
	default:
		if r.LastActiveAt == nil {
			return ""
		}
		return r.LastActiveAt.UTC().Format(time.RFC3339Nano)
	}
}

// memberKeyset renders the WHERE fragment that continues after a cursor
// for the sort. The order is always (column dir, id asc); last_active_at
// puts NULLs last in both directions.
func memberKeyset(sort, dir, col, cursor string) (string, []any, error) {
	fields, err := pagination.Decode(cursor, 4)
	if err != nil {
		return "", nil, err
	}
	if fields[0] != sort || fields[1] != dir {
		return "", nil, pagination.ErrInvalidCursor
	}
	val, id := fields[2], fields[3]
	if _, err := uuid.Parse(id); err != nil {
		return "", nil, pagination.ErrInvalidCursor
	}
	op := ">"
	if dir == tenancy.SortDesc {
		op = "<"
	}

	switch sort {
	case tenancy.MemberSortCreatedAt:
		ts, err := time.Parse(time.RFC3339Nano, val)
		if err != nil {
			return "", nil, pagination.ErrInvalidCursor
		}
		return fmt.Sprintf("(created_at %s ?::timestamptz OR (created_at = ?::timestamptz AND id > ?::uuid))", op),
			[]any{ts.UTC().Format(time.RFC3339Nano), ts.UTC().Format(time.RFC3339Nano), id}, nil
	case tenancy.MemberSortLastActive:
		if val == "" {
			return "(last_active_at IS NULL AND id > ?::uuid)", []any{id}, nil
		}
		ts, err := time.Parse(time.RFC3339Nano, val)
		if err != nil {
			return "", nil, pagination.ErrInvalidCursor
		}
		tv := ts.UTC().Format(time.RFC3339Nano)
		return fmt.Sprintf("(last_active_at %s ?::timestamptz OR (last_active_at = ?::timestamptz AND id > ?::uuid) OR last_active_at IS NULL)", op),
			[]any{tv, tv, id}, nil
	default:
		return fmt.Sprintf("(%s %s ? OR (%s = ? AND id > ?::uuid))", col, op, col),
			[]any{val, val, id}, nil
	}
}

// CountMembers counts the rows ListMembers would return unfiltered: memberships
// with a user and a role.
func (s *Store) CountMembers(ctx context.Context, tenantID string) (int, error) {
	var n int
	err := s.db.NewRaw(`SELECT count(*) FROM memberships m
JOIN users u ON u.id = m.user_id
JOIN roles r ON r.id = m.role_id
WHERE m.tenant_id = ?`, tenantID).Scan(ctx, &n)
	return n, err
}

func (s *Store) ListMembers(ctx context.Context, tenantID string, filter tenancy.MemberListFilter) (tenancy.MemberPage, error) {
	sort := filter.Sort
	if sort == "" {
		sort = tenancy.MemberSortCreatedAt
	}
	col, ok := memberSortColumn(sort)
	if !ok {
		return tenancy.MemberPage{}, fmt.Errorf("tenancy: unknown member sort %q", sort)
	}
	dir := filter.Dir
	if dir == "" {
		dir = tenancy.SortAsc
		if sort == tenancy.MemberSortLastActive {
			dir = tenancy.SortDesc
		}
	}
	if dir != tenancy.SortAsc && dir != tenancy.SortDesc {
		return tenancy.MemberPage{}, fmt.Errorf("tenancy: unknown sort direction %q", dir)
	}
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	if filter.All {
		limit = tenancy.MembersAllCap
	}

	base := membersBase(s.hasSSOIdentities(ctx))
	baseArgs := []any{tenantID, tenantID, tenantID, tenantID}
	conds, condArgs := memberFilterSQL(filter)

	pageConds := append([]string{}, conds...)
	pageArgs := append([]any{}, condArgs...)
	if filter.Cursor != "" {
		frag, kargs, err := memberKeyset(sort, dir, col, filter.Cursor)
		if err != nil {
			return tenancy.MemberPage{}, fmt.Errorf("tenancy: %w", err)
		}
		pageConds = append(pageConds, frag)
		pageArgs = append(pageArgs, kargs...)
	}

	order := fmt.Sprintf("%s %s", col, strings.ToUpper(dir))
	if sort == tenancy.MemberSortLastActive {
		order += " NULLS LAST"
	}
	query := base + " SELECT * FROM base"
	if len(pageConds) > 0 {
		query += " WHERE " + strings.Join(pageConds, " AND ")
	}
	query += " ORDER BY " + order + ", id ASC LIMIT ?"
	args := append(append(append([]any{}, baseArgs...), pageArgs...), limit+1)

	var rows []memberRow
	if err := s.db.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
		return tenancy.MemberPage{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	countQuery := base + " SELECT count(*) FROM base"
	if len(conds) > 0 {
		countQuery += " WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.db.NewRaw(countQuery, append(append([]any{}, baseArgs...), condArgs...)...).Scan(ctx, &total); err != nil {
		return tenancy.MemberPage{}, err
	}

	page := tenancy.MemberPage{Records: make([]tenancy.Member, len(rows)), HasMore: hasMore, Total: total}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(sort, dir, memberCursorValue(last, sort), last.ID)
	}
	return page, nil
}

// lockOrgMembers serializes seat-affecting writes for one organization
// until the transaction ends.
func lockOrgMembers(ctx context.Context, tx bun.Tx, organizationID string) error {
	return planlimit.Lock(ctx, tx, planlimit.Members, organizationID)
}

// countSeatsTotal is the count the seat ceiling applies to.
func countSeatsTotal(ctx context.Context, q bun.IDB, organizationID string) (int, error) {
	members, invites, err := countSeats(ctx, q, organizationID)
	return members + invites, err
}

// seatLimitError converts the shared limit error to the seat error callers
// already match on.
func seatLimitError(err error) error {
	var le *planlimit.Error
	if errors.As(err, &le) {
		return &tenancy.SeatLimitError{Limit: le.Limit, Used: le.Used}
	}
	return err
}

// countSeats counts distinct members across the organization's live
// tenants and its live invites.
func countSeats(ctx context.Context, idb bun.IDB, organizationID string) (members, invites int, err error) {
	if err = idb.NewRaw(`SELECT count(DISTINCT m.user_id) FROM memberships m
JOIN tenants t ON t.id = m.tenant_id
WHERE t.organization_id = ? AND t.deleted_at IS NULL`, organizationID).Scan(ctx, &members); err != nil {
		return 0, 0, err
	}
	if err = idb.NewRaw(`SELECT count(*) FROM pending_invites pi
JOIN tenants t ON t.id = pi.tenant_id
WHERE t.organization_id = ? AND t.deleted_at IS NULL
  AND pi.consumed_at IS NULL AND pi.expires_at > now()`, organizationID).Scan(ctx, &invites); err != nil {
		return 0, 0, err
	}
	return members, invites, nil
}

func (s *Store) CountSeats(ctx context.Context, organizationID string) (int, int, error) {
	return countSeats(ctx, s.db, organizationID)
}

func (s *Store) AddMember(ctx context.Context, p tenancy.AddMemberParams) (tenancy.User, error) {
	if strings.TrimSpace(p.Email) == "" {
		return tenancy.User{}, tenancy.ErrEmailRequired
	}
	resolved, err := s.rbac.ResolveRoleForTenant(ctx, p.TenantID, string(p.Role))
	if err != nil {
		return tenancy.User{}, fmt.Errorf("resolve role %q for tenant %q: %w", p.Role, p.TenantID, err)
	}

	var out tenancy.User
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockOrgMembers(ctx, tx, p.OrganizationID); err != nil {
			return err
		}

		row := new(dbUser)
		err := tx.NewSelect().Model(row).
			Where("organization_id = ? AND lower(email) = lower(?)", p.OrganizationID, p.Email).
			OrderExpr("created_at ASC").Limit(1).Scan(ctx)
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		newSeat := true
		if exists {
			var inTenant bool
			if err := tx.NewRaw("SELECT EXISTS (SELECT 1 FROM memberships WHERE user_id = ? AND tenant_id = ?)", row.ID, p.TenantID).Scan(ctx, &inTenant); err != nil {
				return err
			}
			if inTenant {
				return tenancy.ErrMemberExists
			}
			var inOrg bool
			if err := tx.NewRaw(`SELECT EXISTS (SELECT 1 FROM memberships m JOIN tenants t ON t.id = m.tenant_id
WHERE m.user_id = ? AND t.organization_id = ? AND t.deleted_at IS NULL)`, row.ID, p.OrganizationID).Scan(ctx, &inOrg); err != nil {
				return err
			}
			newSeat = !inOrg
		}

		if newSeat {
			claim := planlimit.Claim{Resource: planlimit.Members, Scope: p.OrganizationID, Limit: p.MaxMembers}
			if err := planlimit.Check(ctx, tx, claim, func(ctx context.Context, q bun.IDB) (int, error) {
				return countSeatsTotal(ctx, q, p.OrganizationID)
			}); err != nil {
				return seatLimitError(err)
			}
		}

		if !exists {
			row = &dbUser{OrganizationID: p.OrganizationID, Email: p.Email}
			if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
				return err
			}
		}
		if _, err := tx.NewInsert().Model(&dbMembership{UserID: row.ID, TenantID: p.TenantID, RoleID: resolved.ID}).Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	if err != nil {
		return tenancy.User{}, err
	}
	return out, nil
}

func (s *Store) CreateInviteWithinLimit(ctx context.Context, organizationID, tenantID, githubLogin string, role tenancy.Role, invitedBy string, maxMembers int, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	// Role resolution uses the store's own connections, so it happens
	// before the transaction and its lock wait.
	resolved, err := s.resolveInviteRole(ctx, tenantID, role)
	if err != nil {
		return tenancy.Invite{}, err
	}
	var out tenancy.Invite
	err = planlimit.Insert(ctx, s.db,
		planlimit.Claim{Resource: planlimit.Members, Scope: organizationID, Limit: maxMembers},
		func(ctx context.Context, q bun.IDB) (int, error) { return countSeatsTotal(ctx, q, organizationID) },
		func(ctx context.Context, tx bun.Tx) error {
			inv, err := insertInviteRow(ctx, tx, tenantID, githubLogin, role, resolved, invitedBy, tenancy.NewInviteSpec(opts))
			if err != nil {
				return err
			}
			out = inv
			return nil
		})
	if err != nil {
		return tenancy.Invite{}, seatLimitError(err)
	}
	return out, nil
}

// isInvalidUUID reports Postgres's invalid_text_representation error: an
// id that is not a uuid cannot name any row.
func isInvalidUUID(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "22P02"
}

// lockAdmins locks the tenant's admin membership rows (ordered, so
// concurrent transactions queue rather than deadlock) and returns their
// user ids. Rows that stopped being admin while waiting are skipped.
func lockAdmins(ctx context.Context, tx bun.Tx, tenantID, adminRoleID string) ([]string, error) {
	if adminRoleID == "" {
		return nil, nil
	}
	var ids []string
	err := tx.NewRaw("SELECT user_id FROM memberships WHERE tenant_id = ? AND role_id = ? ORDER BY user_id FOR UPDATE", tenantID, adminRoleID).Scan(ctx, &ids)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return ids, nil
}

// adminRoleID is the system admin role's id, or "" if it is missing.
func (s *Store) adminRoleID(ctx context.Context) (string, error) {
	role, err := s.rbac.GetSystemRoleByName(ctx, string(tenancy.RoleAdmin))
	if errors.Is(err, rbac.ErrNotFound) {
		return "", nil // no admin role: nothing to guard
	}
	if err != nil {
		return "", err
	}
	return role.ID, nil
}

func (s *Store) ChangeMemberRole(ctx context.Context, tenantID, userID string, role tenancy.Role) (tenancy.RoleChange, error) {
	resolved, err := s.rbac.ResolveRoleForTenant(ctx, tenantID, string(role))
	if err != nil {
		return tenancy.RoleChange{}, fmt.Errorf("resolve role %q for tenant %q: %w", role, tenantID, err)
	}
	adminID, err := s.adminRoleID(ctx)
	if err != nil {
		return tenancy.RoleChange{}, err
	}

	var out tenancy.RoleChange
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		admins, err := lockAdmins(ctx, tx, tenantID, adminID)
		if err != nil {
			return err
		}

		var m dbMembership
		err = tx.NewSelect().Model(&m).Where("user_id = ? AND tenant_id = ?", userID, tenantID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return err
		}

		var prevName string
		if err := tx.NewRaw("SELECT name FROM roles WHERE id = ?", m.RoleID).Scan(ctx, &prevName); err != nil {
			return err
		}
		out = tenancy.RoleChange{PreviousRole: tenancy.Role(prevName)}

		if adminID != "" && m.RoleID == adminID && resolved.ID != adminID && len(admins) <= 1 {
			return tenancy.ErrLastAdmin
		}

		if m.RoleID == resolved.ID {
			ms := m.toDomain()
			ms.Role = role
			out.Membership = ms
			return nil
		}

		m.RoleID = resolved.ID
		if _, err := tx.NewUpdate().Model(&m).Column("role_id").Where("user_id = ? AND tenant_id = ?", userID, tenantID).Exec(ctx); err != nil {
			return err
		}
		ms := m.toDomain()
		ms.Role = role
		out.Membership = ms
		out.Changed = true

		// Tokens snapshot a role at creation; revoke the member's tokens
		// here that carry any permission the new role does not grant.
		var live []bool
		if err := tx.NewRaw(`UPDATE api_tokens t SET revoked_at = now()
WHERE t.tenant_id = ? AND t.created_by = ? AND t.revoked_at IS NULL AND t.role_id <> ?
  AND EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = t.role_id
      AND NOT EXISTS (SELECT 1 FROM role_permissions np WHERE np.role_id = ? AND np.permission_key = rp.permission_key))
RETURNING (t.expires_at IS NULL OR t.expires_at > now())`, tenantID, userID, resolved.ID, resolved.ID).Scan(ctx, &live); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		out.TokensRevoked = countTrue(live)

		// The system admin role holds every permission, so nothing the
		// member could have invited exceeds it.
		if resolved.ID != adminID {
			out.InvitesRevoked, err = revokeInvitesExceedingRole(ctx, tx, tenantID, userID, resolved.ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if isInvalidUUID(err) {
			return tenancy.RoleChange{}, tenancy.ErrNotFound
		}
		return tenancy.RoleChange{}, err
	}
	return out, nil
}

// revokeInvitesExceedingRole deletes the live pending invites userID issued
// in the tenant whose role grants a permission roleID lacks, and returns
// how many. An invite hands its role to whoever accepts it, so it must not
// outlive the issuer's authority to grant that role. Invites with no
// recorded inviter are not touched: without a known inviter there is
// nothing to compare against.
func revokeInvitesExceedingRole(ctx context.Context, tx bun.Tx, tenantID, userID, roleID string) (int, error) {
	var ids []string
	err := tx.NewRaw(`DELETE FROM pending_invites pi
WHERE pi.tenant_id = ? AND pi.invited_by = ? AND pi.consumed_at IS NULL AND pi.expires_at > now()
  AND pi.role_id <> ?
  AND EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = pi.role_id
      AND NOT EXISTS (SELECT 1 FROM role_permissions np WHERE np.role_id = ? AND np.permission_key = rp.permission_key))
RETURNING pi.id`, tenantID, userID, roleID, roleID).Scan(ctx, &ids)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return len(ids), nil
}

// revokeInvitesOf deletes every live pending invite userID issued in the
// tenant, and returns how many. The inviter's user row may be deleted
// right after, which would leave the invites unattributed and so beyond
// this check. Invites that already have no inviter are not revoked: no
// inviter is known.
func revokeInvitesOf(ctx context.Context, tx bun.Tx, tenantID, userID string) (int, error) {
	var ids []string
	err := tx.NewRaw(`DELETE FROM pending_invites
WHERE tenant_id = ? AND invited_by = ? AND consumed_at IS NULL AND expires_at > now()
RETURNING id`, tenantID, userID).Scan(ctx, &ids)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return len(ids), nil
}

// deleteUserWithoutOrgRole deletes userID's row unless the user holds an
// organization membership: leaving a tenant never touches the
// organization layer, and deleting the row would cascade the membership
// away, possibly the organization's last owner. It takes the same lock as
// organization membership writes, so a concurrent grant is seen.
//
// The user's tokens are revoked first: deleting the row clears their
// created_by, leaving nothing to say whose they were. Locking the row
// before that holds off a concurrent mint for the user until the delete
// has committed and the mint's foreign key fails.
func deleteUserWithoutOrgRole(ctx context.Context, tx bun.Tx, userID string) (bool, error) {
	var orgID string
	err := tx.NewRaw("SELECT organization_id FROM users WHERE id = ?", userID).Scan(ctx, &orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := orgaccesspg.LockOwners(ctx, tx, orgID); err != nil {
		return false, err
	}
	var deletable bool
	err = tx.NewRaw(`SELECT NOT EXISTS (SELECT 1 FROM org_memberships om WHERE om.user_id = u.id)
FROM users u WHERE u.id = ? FOR UPDATE OF u`, userID).Scan(ctx, &deletable)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !deletable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.NewRaw("UPDATE api_tokens SET revoked_at = now() WHERE created_by = ? AND revoked_at IS NULL", userID).Exec(ctx); err != nil {
		return false, err
	}
	res, err := tx.NewDelete().Model((*dbUser)(nil)).
		Where("id = ?", userID).
		Where("NOT EXISTS (SELECT 1 FROM org_memberships om WHERE om.user_id = u.id)").
		Exec(ctx)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func countTrue(bs []bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

// RevokeTokensOfUser revokes every live API token userID created, in any
// tenant, and reports how many were still usable.
func (s *Store) RevokeTokensOfUser(ctx context.Context, userID string) (int, error) {
	var live []bool
	err := s.db.NewRaw(`UPDATE api_tokens SET revoked_at = now()
WHERE created_by = ? AND revoked_at IS NULL
RETURNING (expires_at IS NULL OR expires_at > now())`, userID).Scan(ctx, &live)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		if isInvalidUUID(err) {
			return 0, nil
		}
		return 0, err
	}
	return countTrue(live), nil
}

func (s *Store) RemoveMember(ctx context.Context, tenantID, userID string) (tenancy.MemberRemoval, error) {
	return s.removeMember(ctx, tenantID, userID, false)
}

func (s *Store) RemoveMemberKeepingOrgRoles(ctx context.Context, tenantID, userID string) (tenancy.MemberRemoval, error) {
	return s.removeMember(ctx, tenantID, userID, true)
}

func (s *Store) removeMember(ctx context.Context, tenantID, userID string, keepOrgRoles bool) (tenancy.MemberRemoval, error) {
	adminID, err := s.adminRoleID(ctx)
	if err != nil {
		return tenancy.MemberRemoval{}, err
	}

	var out tenancy.MemberRemoval
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if keepOrgRoles {
			// Serializes removals of the organization's members, so two
			// tenants' removals of one user can't each count the other's
			// membership as remaining.
			var orgID string
			if err := tx.NewRaw("SELECT organization_id FROM users WHERE id = ?", userID).Scan(ctx, &orgID); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return tenancy.ErrNotFound
				}
				return err
			}
			if err := lockOrgMembers(ctx, tx, orgID); err != nil {
				return err
			}
		}
		admins, err := lockAdmins(ctx, tx, tenantID, adminID)
		if err != nil {
			return err
		}

		var m dbMembership
		err = tx.NewSelect().Model(&m).Where("user_id = ? AND tenant_id = ?", userID, tenantID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return err
		}
		if adminID != "" && m.RoleID == adminID && len(admins) <= 1 {
			return tenancy.ErrLastAdmin
		}

		if _, err := tx.NewDelete().Model((*dbMembership)(nil)).Where("user_id = ? AND tenant_id = ?", userID, tenantID).Exec(ctx); err != nil {
			return err
		}

		var liveSessions []bool
		if err := tx.NewRaw(`UPDATE sessions SET revoked_at = now()
WHERE user_id = ? AND tenant_id = ? AND revoked_at IS NULL
RETURNING (expires_at > now())`, userID, tenantID).Scan(ctx, &liveSessions); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		out.SessionsRevoked = countTrue(liveSessions)

		var liveTokens []bool
		if err := tx.NewRaw(`UPDATE api_tokens SET revoked_at = now()
WHERE tenant_id = ? AND created_by = ? AND revoked_at IS NULL
RETURNING (expires_at IS NULL OR expires_at > now())`, tenantID, userID).Scan(ctx, &liveTokens); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		out.TokensRevoked = countTrue(liveTokens)

		out.InvitesRevoked, err = revokeInvitesOf(ctx, tx, tenantID, userID)
		if err != nil {
			return err
		}

		var orgID string
		if err := tx.NewRaw("SELECT organization_id FROM users WHERE id = ?", userID).Scan(ctx, &orgID); err != nil {
			return err
		}
		var remaining int
		if err := tx.NewRaw(`SELECT count(*) FROM memberships m JOIN tenants t ON t.id = m.tenant_id
WHERE m.user_id = ? AND t.organization_id = ? AND t.deleted_at IS NULL`, userID, orgID).Scan(ctx, &remaining); err != nil {
			return err
		}
		if remaining == 0 && keepOrgRoles {
			var held bool
			if err := tx.NewRaw("SELECT EXISTS (SELECT 1 FROM org_memberships WHERE user_id = ?)", userID).Scan(ctx, &held); err != nil {
				return err
			}
			if held {
				return tenancy.ErrLastOrgTenant
			}
		}
		if remaining == 0 {
			deleted, err := deleteUserWithoutOrgRole(ctx, tx, userID)
			if err != nil {
				return err
			}
			out.UserDeleted = deleted
		}
		return nil
	})
	if err != nil {
		if isInvalidUUID(err) {
			return tenancy.MemberRemoval{}, tenancy.ErrNotFound
		}
		return tenancy.MemberRemoval{}, err
	}
	return out, nil
}
