package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func (s *Store) CreateServicePrincipal(ctx context.Context, tenantID, name, description, roleID, createdBy string) (auth.ServicePrincipal, error) {
	row := &servicePrincipal{
		TenantID:    tenantID,
		Name:        name,
		Description: description,
		RoleID:      roleID,
		CreatedBy:   strPtr(createdBy),
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return auth.ServicePrincipal{}, auth.ErrServicePrincipalNameTaken
		}
		return auth.ServicePrincipal{}, err
	}
	return s.toServicePrincipal(ctx, *row, nil)
}

// liveTokenCountColumn counts the live (unrevoked, unexpired) tokens of the
// principal row aliased sp, as token_count.
const liveTokenCountColumn = /* #nosec G101 */ `(SELECT count(*) FROM api_tokens AS live
  WHERE live.service_principal_id = sp.id AND live.tenant_id = sp.tenant_id
    AND live.revoked_at IS NULL AND (live.expires_at IS NULL OR live.expires_at > now())) AS token_count`

// selectServicePrincipals selects principal rows with their token_count.
func selectServicePrincipals(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().Model((*servicePrincipal)(nil)).
		ColumnExpr("sp.*").
		ColumnExpr(liveTokenCountColumn)
}

func (s *Store) GetServicePrincipal(ctx context.Context, tenantID, id string) (auth.ServicePrincipal, error) {
	var row servicePrincipal
	err := selectServicePrincipals(s.db).
		Where("sp.id = ? AND sp.tenant_id = ?", id, tenantID).
		Where("sp.deleted_at IS NULL").
		Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ServicePrincipal{}, tenancy.ErrNotFound
	}
	if err != nil {
		return auth.ServicePrincipal{}, err
	}
	return s.toServicePrincipal(ctx, row, nil)
}

// ListServicePrincipals keyset-paginates live principals by (created_at, id).
func (s *Store) ListServicePrincipals(ctx context.Context, tenantID string, filter auth.ServicePrincipalListFilter) (auth.ServicePrincipalPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	q := selectServicePrincipals(s.db).
		Where("sp.tenant_id = ?", tenantID).
		Where("sp.deleted_at IS NULL")
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return auth.ServicePrincipalPage{}, fmt.Errorf("auth: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return auth.ServicePrincipalPage{}, fmt.Errorf("auth: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(sp.created_at, sp.id) > (?, ?)", createdAt, id)
	}
	var rows []servicePrincipal
	if err := q.OrderExpr("sp.created_at ASC, sp.id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return auth.ServicePrincipalPage{}, err
	}
	page := auth.ServicePrincipalPage{HasMore: len(rows) > limit}
	if page.HasMore {
		rows = rows[:limit]
	}
	roleNames := map[string]tenancy.Role{}
	page.Records = make([]auth.ServicePrincipal, len(rows))
	for i, row := range rows {
		sp, err := s.toServicePrincipal(ctx, row, roleNames)
		if err != nil {
			return auth.ServicePrincipalPage{}, err
		}
		page.Records[i] = sp
	}
	if page.HasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (s *Store) UpdateServicePrincipal(ctx context.Context, tenantID, id string, update auth.ServicePrincipalUpdate) (auth.ServicePrincipal, error) {
	q := s.db.NewUpdate().Model((*servicePrincipal)(nil)).
		Set("updated_at = now()").
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Where("deleted_at IS NULL").
		Returning("sp.*, " + liveTokenCountColumn)
	if update.Name != nil {
		q = q.Set("name = ?", *update.Name)
	}
	if update.Description != nil {
		q = q.Set("description = ?", *update.Description)
	}
	if update.RoleID != nil {
		q = q.Set("role_id = ?", *update.RoleID)
	}
	if update.Disabled != nil {
		if *update.Disabled {
			q = q.Set("disabled_at = COALESCE(disabled_at, now())")
		} else {
			q = q.Set("disabled_at = NULL")
		}
	}
	var row servicePrincipal
	if err := q.Scan(ctx, &row); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ServicePrincipal{}, tenancy.ErrNotFound
		}
		if isUniqueViolation(err) {
			return auth.ServicePrincipal{}, auth.ErrServicePrincipalNameTaken
		}
		return auth.ServicePrincipal{}, err
	}
	return s.toServicePrincipal(ctx, row, nil)
}

func (s *Store) DeleteServicePrincipal(ctx context.Context, tenantID, id string) (int, error) {
	var revoked int
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model((*servicePrincipal)(nil)).
			Set("deleted_at = now(), updated_at = now()").
			Where("id = ? AND tenant_id = ?", id, tenantID).
			Where("deleted_at IS NULL").
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return tenancy.ErrNotFound
		}
		res, err = tx.NewUpdate().Model((*apiToken)(nil)).
			Set("revoked_at = now()").
			Where("service_principal_id = ? AND tenant_id = ?", id, tenantID).
			Where("revoked_at IS NULL").
			Exec(ctx)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		revoked = int(n)
		return err
	})
	return revoked, err
}

func (s *Store) CreateServicePrincipalToken(ctx context.Context, tenantID, servicePrincipalID, name string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	if len(scope.Permissions) == 0 {
		return auth.Token{}, errors.New("auth: a service principal token needs at least one permission")
	}
	if err := validateScope(scope); err != nil {
		return auth.Token{}, err
	}
	plaintext, hash, err := auth.GenerateToken()
	if err != nil {
		return auth.Token{}, err
	}
	row := &apiToken{
		TenantID:           tenantID,
		Name:               name,
		TokenHash:          hash,
		ExpiresAt:          expiresAt,
		RegistryScope:      string(scope.RegistryScope),
		ServicePrincipalID: &servicePrincipalID,
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// FOR SHARE: a concurrent delete waits for this token and then
		// revokes it with the rest.
		sp, err := liveServicePrincipal(ctx, tx, tenantID, servicePrincipalID, true)
		if err != nil {
			return err
		}
		if sp.DisabledAt != nil {
			return auth.ErrServicePrincipalDisabled
		}
		row.RoleID = sp.RoleID
		return insertToken(ctx, tx, row, scope)
	})
	if err != nil {
		return auth.Token{}, err
	}
	roleName, err := roleNameByID(ctx, s.db, row.RoleID)
	if err != nil {
		return auth.Token{}, err
	}
	return auth.Token{
		ID:                 row.ID,
		TenantID:           row.TenantID,
		Name:               row.Name,
		Role:               roleName,
		Plaintext:          plaintext,
		CreatedAt:          row.CreatedAt,
		ExpiresAt:          row.ExpiresAt,
		ServicePrincipalID: servicePrincipalID,
		Scope:              normalizedScope(scope),
	}, nil
}

func (s *Store) RevokeServicePrincipalToken(ctx context.Context, tenantID, servicePrincipalID, tokenID string) error {
	res, err := s.db.NewUpdate().Model((*apiToken)(nil)).
		Set("revoked_at = COALESCE(revoked_at, now())").
		Where("id = ? AND tenant_id = ? AND service_principal_id = ?", tokenID, tenantID, servicePrincipalID).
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

// liveServicePrincipal reads tenantID's undeleted principal id, share-locking
// the row when asked.
func liveServicePrincipal(ctx context.Context, db bun.IDB, tenantID, id string, forShare bool) (servicePrincipal, error) {
	var row servicePrincipal
	q := db.NewSelect().Model(&row).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Where("deleted_at IS NULL")
	if forShare {
		q = q.For("SHARE")
	}
	if err := q.Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return servicePrincipal{}, tenancy.ErrNotFound
		}
		return servicePrincipal{}, err
	}
	return row, nil
}

// toServicePrincipal renders row, resolving its role name through cache
// when one is given.
func (s *Store) toServicePrincipal(ctx context.Context, row servicePrincipal, cache map[string]tenancy.Role) (auth.ServicePrincipal, error) {
	roleName, ok := cache[row.RoleID]
	if !ok {
		var err error
		roleName, err = roleNameByID(ctx, s.db, row.RoleID)
		if err != nil {
			return auth.ServicePrincipal{}, err
		}
		if cache != nil {
			cache[row.RoleID] = roleName
		}
	}
	return auth.ServicePrincipal{
		ID:          row.ID,
		TenantID:    row.TenantID,
		Name:        row.Name,
		Description: row.Description,
		Role:        roleName,
		RoleID:      row.RoleID,
		CreatedBy:   strVal(row.CreatedBy),
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
		Disabled:    row.DisabledAt != nil,
		DisabledAt:  row.DisabledAt,
		TokenCount:  row.TokenCount,
	}, nil
}

// isUniqueViolation reports whether err is a Postgres unique violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ auth.ServicePrincipalStore = (*Store)(nil)
