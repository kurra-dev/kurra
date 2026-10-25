package postgres

import (
	"context"
	"database/sql"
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
