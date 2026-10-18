package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// GetUserByEmail finds the user AddMember would reuse for an email, whatever
// its case, so a check on one is a check on the other.
func TestGetUserByEmail_MatchesAsAddMemberDoes(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, tenantID := e.orgAndTenant(t)
	u := e.add(t, orgID, tenantID, "victim@example.com", tenancy.RoleReader)

	got, err := e.tenancy.GetUserByEmail(ctx, orgID, "Victim@Example.COM")
	if err != nil || got.ID != u.ID {
		t.Fatalf("GetUserByEmail(case variant) = %+v, %v; want %s", got, err, u.ID)
	}
	joined, err := e.tenancy.AddMember(ctx, tenancy.AddMemberParams{OrganizationID: orgID, TenantID: e.tenantIn(t, orgID), Email: "VICTIM@example.com", Role: tenancy.RoleReader})
	if err != nil || joined.ID != got.ID {
		t.Fatalf("AddMember(case variant) = %+v, %v; want the same user %s", joined, err, got.ID)
	}
}
