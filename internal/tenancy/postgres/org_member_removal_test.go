package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Removing an organization owner from their last tenant keeps their account
// and organization role: they still sign in, to an organization session.
func TestRemoveMember_LastTenantKeepsOrganizationRole(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()

	orgID, tenantID := e.orgAndTenant(t)
	e.add(t, orgID, tenantID, "admin@example.com", tenancy.RoleAdmin)
	owner := e.add(t, orgID, tenantID, "owner@example.com", tenancy.RoleReader)
	e.exec(t, "INSERT INTO org_memberships (user_id, organization_id, role, created_at) VALUES (?, ?, 'owner', now())", owner.ID, orgID)

	res, err := e.tenancy.RemoveMember(ctx, tenantID, owner.ID)
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if res.UserDeleted {
		t.Fatal("the owner's account was deleted with their last tenant")
	}
	var role string
	if err := e.db.NewRaw("SELECT role FROM org_memberships WHERE user_id = ?", owner.ID).Scan(ctx, &role); err != nil || role != "owner" {
		t.Fatalf("organization role = %q, %v; want owner", role, err)
	}
}
