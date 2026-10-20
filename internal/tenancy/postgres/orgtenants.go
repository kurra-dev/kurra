package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// dbOrgTenantRow scans ListOrgTenants' query: a tenant plus its counts.
type dbOrgTenantRow struct {
	ID             string         `bun:"id"`
	OrganizationID string         `bun:"organization_id"`
	Name           string         `bun:"name"`
	Slug           string         `bun:"slug"`
	MaxUpstreams   int            `bun:"max_upstreams"`
	Settings       map[string]any `bun:"settings,type:jsonb"`
	CreatedAt      time.Time      `bun:"created_at"`
	DeletedAt      *time.Time     `bun:"deleted_at"`
	PurgeStartedAt *time.Time     `bun:"purge_started_at"`
	MemberCount    int            `bun:"member_count"`
	RegistryCount  int            `bun:"registry_count"`
	TokenCount     int            `bun:"token_count"`
}

// ListOrgTenants returns one page of an organization's tenants, ordered by
// (name, id), with member, registry and token counts. The page is selected
// first and the three counts are aggregated for just those tenants in the
// same statement, so the cost does not grow with the page size.
func (s *Store) ListOrgTenants(ctx context.Context, organizationID string, filter tenancy.OrgTenantListFilter) (tenancy.OrgTenantPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	where := "t.organization_id = ?"
	args := []any{organizationID}
	if !filter.IncludeDeleted {
		where += " AND t.deleted_at IS NULL"
	}
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return tenancy.OrgTenantPage{}, fmt.Errorf("tenancy: %w", err)
		}
		where += " AND (t.name, t.id) > (?, ?)"
		args = append(args, fields[0], id)
	}
	args = append(args, limit+1)

	query := `
WITH page AS (
  SELECT t.id, t.organization_id, t.name, t.slug, t.max_upstreams, t.settings, t.created_at, t.deleted_at, t.purge_started_at
  FROM tenants t
  WHERE ` + where + `
  ORDER BY t.name ASC, t.id ASC
  LIMIT ?
)
SELECT p.id, p.organization_id, p.name, p.slug, p.max_upstreams, p.settings, p.created_at, p.deleted_at, p.purge_started_at,
       COALESCE(m.n, 0) AS member_count,
       COALESCE(r.n, 0) AS registry_count,
       COALESCE(k.n, 0) AS token_count
FROM page p
LEFT JOIN (SELECT tenant_id, count(*) AS n FROM memberships
           WHERE tenant_id IN (SELECT id FROM page) GROUP BY tenant_id) m ON m.tenant_id = p.id
LEFT JOIN (SELECT tenant_id, count(*) AS n FROM registries
           WHERE deleted_at IS NULL AND tenant_id IN (SELECT id FROM page) GROUP BY tenant_id) r ON r.tenant_id = p.id
LEFT JOIN (SELECT tenant_id, count(*) AS n FROM api_tokens
           WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
             AND tenant_id IN (SELECT id FROM page) GROUP BY tenant_id) k ON k.tenant_id = p.id
ORDER BY p.name ASC, p.id ASC`

	var rows []dbOrgTenantRow
	if err := s.db.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
		return tenancy.OrgTenantPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	total := s.db.NewSelect().Model((*dbTenant)(nil)).Where("organization_id = ?", organizationID)
	if !filter.IncludeDeleted {
		total = total.Where("deleted_at IS NULL")
	}
	n, err := total.Count(ctx)
	if err != nil {
		return tenancy.OrgTenantPage{}, err
	}

	page := tenancy.OrgTenantPage{Records: make([]tenancy.OrgTenant, len(rows)), HasMore: hasMore, Total: n}
	for i, r := range rows {
		page.Records[i] = tenancy.OrgTenant{
			Tenant: tenancy.Tenant{
				ID: r.ID, OrganizationID: r.OrganizationID, Name: r.Name, Slug: r.Slug,
				MaxUpstreams: r.MaxUpstreams, Settings: r.Settings, CreatedAt: r.CreatedAt,
			},
			MemberCount:    r.MemberCount,
			RegistryCount:  r.RegistryCount,
			TokenCount:     r.TokenCount,
			DeletedAt:      r.DeletedAt,
			PurgeStartedAt: r.PurgeStartedAt,
		}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
}

func (s *Store) GetDeletedTenant(ctx context.Context, organizationID, id string) (tenancy.Tenant, error) {
	row := new(dbTenant)
	err := s.db.NewSelect().Model(row).
		Where("id = ? AND organization_id = ? AND deleted_at IS NOT NULL", id, organizationID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) RestoreTenant(ctx context.Context, organizationID, id string) (tenancy.Tenant, error) {
	return s.RestoreTenantWithinLimit(ctx, organizationID, id, 0)
}

func (s *Store) RestoreTenantWithinLimit(ctx context.Context, organizationID, id string, maxTenants int) (tenancy.Tenant, error) {
	var out tenancy.Tenant
	err := planlimit.Insert(ctx, s.db,
		planlimit.Claim{Resource: planlimit.Tenants, Scope: organizationID, Limit: maxTenants},
		func(ctx context.Context, q bun.IDB) (int, error) { return countLiveTenants(ctx, q, organizationID) },
		func(ctx context.Context, tx bun.Tx) error {
			var err error
			out, err = restoreTenant(ctx, tx, organizationID, id)
			return err
		})
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return out, nil
}

// restoreTenant runs in a transaction that holds the organization's tenant
// lock.
func restoreTenant(ctx context.Context, tx bun.Tx, organizationID, id string) (tenancy.Tenant, error) {
	row := new(dbTenant)
	res, err := tx.NewUpdate().Model(row).
		Set("deleted_at = NULL").
		Where("id = ? AND organization_id = ? AND deleted_at IS NOT NULL AND purge_started_at IS NULL", id, organizationID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return tenancy.Tenant{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Nothing matched: absent, not removed, or its purge has started.
		purging, err := tx.NewSelect().Model((*dbTenant)(nil)).
			Where("id = ? AND organization_id = ? AND purge_started_at IS NOT NULL", id, organizationID).
			Exists(ctx)
		if err != nil {
			return tenancy.Tenant{}, err
		}
		if purging {
			return tenancy.Tenant{}, tenancy.ErrPurging
		}
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	// Nothing was revoked when the tenant was removed: the rows simply
	// stopped authenticating. Revoke them now so the restore does not
	// revive access.
	for _, stmt := range []string{
		"UPDATE api_tokens SET revoked_at = now() WHERE tenant_id = ? AND revoked_at IS NULL",
		"UPDATE sessions SET revoked_at = now() WHERE tenant_id = ? AND revoked_at IS NULL",
		"UPDATE service_principals SET disabled_at = now() WHERE tenant_id = ? AND disabled_at IS NULL",
		"DELETE FROM memberships WHERE tenant_id = ?",
		"DELETE FROM pending_invites WHERE tenant_id = ? AND consumed_at IS NULL",
	} {
		if _, err := tx.NewRaw(stmt, id).Exec(ctx); err != nil {
			return tenancy.Tenant{}, err
		}
	}
	return row.toDomain(), nil
}

func (s *Store) DeletedTenantMemberIDs(ctx context.Context, organizationID, id string) ([]string, error) {
	var ids []string
	err := s.db.NewRaw(`SELECT m.user_id FROM memberships m JOIN tenants t ON t.id = m.tenant_id
WHERE t.id = ? AND t.organization_id = ? AND t.deleted_at IS NOT NULL`, id, organizationID).Scan(ctx, &ids)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		if isInvalidUUID(err) {
			return nil, nil
		}
		return nil, err
	}
	return ids, nil
}

func (s *Store) GetDeletedTenantBySlug(ctx context.Context, organizationID, slug string) (tenancy.Tenant, error) {
	row := new(dbTenant)
	err := s.db.NewSelect().Model(row).
		Where("slug = ? AND organization_id = ? AND deleted_at IS NOT NULL", slug, organizationID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return tenancy.Tenant{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) BeginTenantPurge(ctx context.Context, organizationID, id string) (time.Time, error) {
	row := new(dbTenant)
	res, err := s.db.NewUpdate().Model(row).
		Set("purge_started_at = COALESCE(purge_started_at, now())").
		Where("id = ? AND organization_id = ? AND deleted_at IS NOT NULL", id, organizationID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 || row.PurgeStartedAt == nil {
		return time.Time{}, tenancy.ErrNotFound
	}
	return *row.PurgeStartedAt, nil
}

func (s *Store) ListPurgingTenants(ctx context.Context, limit int) ([]tenancy.Tenant, error) {
	var rows []dbTenant
	err := s.db.NewSelect().Model(&rows).
		Where("deleted_at IS NOT NULL AND purge_started_at IS NOT NULL").
		OrderExpr("purge_started_at ASC, id ASC").
		Limit(limit).
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]tenancy.Tenant, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) FinishTenantPurge(ctx context.Context, organizationID, id string) error {
	res, err := s.db.NewDelete().Model((*dbTenant)(nil)).
		Where("id = ? AND organization_id = ? AND deleted_at IS NOT NULL AND purge_started_at IS NOT NULL", id, organizationID).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

func (s *Store) DiscardTenant(ctx context.Context, organizationID, id string) error {
	res, err := s.db.NewDelete().Model((*dbTenant)(nil)).
		Where("id = ? AND organization_id = ? AND deleted_at IS NULL", id, organizationID).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}
