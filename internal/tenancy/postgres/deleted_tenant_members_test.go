package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// DeletedTenantMemberIDs lists a removed tenant's members, and nothing for a
// live tenant or another organization's.
func TestDeletedTenantMemberIDs(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	u := e.add(t, orgID, tenantID, "u@example.com", tenancy.RoleAdmin)

	if ids, err := e.tenancy.DeletedTenantMemberIDs(ctx, orgID, tenantID); err != nil || len(ids) != 0 {
		t.Fatalf("live tenant: %v, %v; want none", ids, err)
	}
	if err := e.tenancy.DeleteTenant(ctx, tenantID); err != nil {
		t.Fatal(err)
	}
	ids, err := e.tenancy.DeletedTenantMemberIDs(ctx, orgID, tenantID)
	if err != nil || len(ids) != 1 || ids[0] != u.ID {
		t.Fatalf("removed tenant: %v, %v; want [%s]", ids, err, u.ID)
	}
	otherOrg, _ := e.orgAndTenant(t)
	if ids, err := e.tenancy.DeletedTenantMemberIDs(ctx, otherOrg, tenantID); err != nil || len(ids) != 0 {
		t.Fatalf("another organization: %v, %v; want none", ids, err)
	}
}
