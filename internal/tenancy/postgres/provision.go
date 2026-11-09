package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var _ tenancy.OrganizationProvisioner = (*Store)(nil)

func (s *Store) ProvisionOrganization(ctx context.Context, p tenancy.NewOrganization) (tenancy.ProvisionedOrganization, error) {
	var adminRoleID string
	if p.OwnerEmail != "" {
		role, err := s.rbac.GetSystemRoleByName(ctx, string(tenancy.RoleAdmin))
		if err != nil {
			return tenancy.ProvisionedOrganization{}, fmt.Errorf("resolve admin role: %w", err)
		}
		adminRoleID = role.ID
	}

	var out tenancy.ProvisionedOrganization
	err := s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context, tx bun.Tx) error {
		if p.MaxDeploymentTenants > 0 {
			claim := planlimit.Claim{Resource: planlimit.DeploymentTenants, Scope: planlimit.DeploymentScope, Limit: p.MaxDeploymentTenants}
			if err := planlimit.Lock(ctx, tx, claim.Resource, claim.Scope); err != nil {
				return err
			}
			if err := planlimit.Check(ctx, tx, claim, countDeploymentTenants); err != nil {
				return err
			}
		}
		o := &dbOrganizationRef{Name: p.Name}
		if _, err := tx.NewInsert().Model(o).Returning("*").Exec(ctx); err != nil {
			return fmt.Errorf("create organization: %w", err)
		}
		t := &dbTenant{OrganizationID: o.ID, Name: p.TenantName, Slug: p.TenantSlug}
		if _, err := tx.NewInsert().Model(t).Returning("*").Exec(ctx); err != nil {
			return fmt.Errorf("create tenant: %w", err)
		}
		out.Organization = o.toDomain()
		out.Tenant = t.toDomain()
		if p.OwnerEmail == "" {
			return nil
		}

		u := &dbUser{OrganizationID: o.ID, Email: p.OwnerEmail}
		if _, err := tx.NewInsert().Model(u).Returning("*").Exec(ctx); err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		if _, err := tx.NewInsert().Model(&dbMembership{UserID: u.ID, TenantID: t.ID, RoleID: adminRoleID}).Exec(ctx); err != nil {
			return fmt.Errorf("grant admin membership: %w", err)
		}
		if _, err := tx.NewRaw("INSERT INTO org_memberships (user_id, organization_id, role) VALUES (?, ?, ?)",
			u.ID, o.ID, tenancy.OrgRoleOwner).Exec(ctx); err != nil {
			return fmt.Errorf("grant organization owner: %w", err)
		}
		out.Owner = u.toDomain()
		return nil
	})
	if err != nil {
		return tenancy.ProvisionedOrganization{}, err
	}
	return out, nil
}

var _ tenancy.OwnerClaimer = (*Store)(nil)

func (s *Store) ClaimOrganizationOwner(ctx context.Context, tenantID, email string) (tenancy.User, bool, error) {
	role, err := s.rbac.GetSystemRoleByName(ctx, string(tenancy.RoleAdmin))
	if err != nil {
		return tenancy.User{}, false, fmt.Errorf("resolve admin role: %w", err)
	}

	var user tenancy.User
	var claimed bool
	err = s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context, tx bun.Tx) error {
		t := new(dbTenant)
		if err := tx.NewSelect().Model(t).Where("id = ? AND deleted_at IS NULL", tenantID).Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return tenancy.ErrNotFound
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`,
			"kurra:organization-owner-claim:"+t.OrganizationID); err != nil {
			return err
		}
		// An owner with this same email is a claim whose caller failed after
		// it committed; letting it through again lets that caller finish.
		owned, err := tx.NewSelect().TableExpr("org_memberships AS om").
			Join("JOIN users AS ou ON ou.id = om.user_id").
			Where("om.organization_id = ? AND om.role = ?", t.OrganizationID, tenancy.OrgRoleOwner).
			Where("lower(ou.email) <> lower(?)", email).Exists(ctx)
		if err != nil || owned {
			return err
		}

		u := new(dbUser)
		err = tx.NewSelect().Model(u).
			Where("organization_id = ? AND lower(email) = lower(?)", t.OrganizationID, email).
			OrderExpr("created_at ASC").Limit(1).Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			u = &dbUser{OrganizationID: t.OrganizationID, Email: email}
			_, err = tx.NewInsert().Model(u).Returning("*").Exec(ctx)
		}
		if err != nil {
			return fmt.Errorf("resolve user: %w", err)
		}
		if _, err := tx.NewInsert().Model(&dbMembership{UserID: u.ID, TenantID: t.ID, RoleID: role.ID}).
			On("CONFLICT (user_id, tenant_id) DO UPDATE SET role_id = EXCLUDED.role_id").Exec(ctx); err != nil {
			return fmt.Errorf("grant admin membership: %w", err)
		}
		if _, err := tx.NewRaw(`INSERT INTO org_memberships (user_id, organization_id, role) VALUES (?, ?, ?)
			ON CONFLICT (user_id, organization_id) DO UPDATE SET role = EXCLUDED.role`,
			u.ID, t.OrganizationID, tenancy.OrgRoleOwner).Exec(ctx); err != nil {
			return fmt.Errorf("grant organization owner: %w", err)
		}
		user, claimed = u.toDomain(), true
		return nil
	})
	if err != nil {
		return tenancy.User{}, false, err
	}
	return user, claimed, nil
}
