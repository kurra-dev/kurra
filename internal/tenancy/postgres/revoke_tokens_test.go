package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// RevokeTokensOfUser ends every token the user created, in every tenant, and
// no one else's.
func TestRevokeTokensOfUser_EveryTenantOnlyThatUser(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()
	orgID, a := e.orgAndTenant(t)
	b := e.tenantIn(t, orgID)
	u := e.add(t, orgID, a, "u@example.com", tenancy.RoleAdmin)
	e.add(t, orgID, b, "u@example.com", tenancy.RoleAdmin)
	other := e.add(t, orgID, a, "other@example.com", tenancy.RoleAdmin)
	e.token(t, a, "u-a", tenancy.RoleAdmin, u.ID)
	e.token(t, b, "u-b", tenancy.RoleAdmin, u.ID)
	e.token(t, a, "other", tenancy.RoleAdmin, other.ID)

	n, err := e.tenancy.RevokeTokensOfUser(ctx, u.ID)
	if err != nil || n != 2 {
		t.Fatalf("RevokeTokensOfUser = %d, %v; want 2", n, err)
	}
	var live int
	if err := e.db.NewRaw("SELECT count(*) FROM api_tokens WHERE created_by = ? AND revoked_at IS NULL", u.ID).Scan(ctx, &live); err != nil || live != 0 {
		t.Fatalf("user's live tokens = %d, %v; want 0", live, err)
	}
	if err := e.db.NewRaw("SELECT count(*) FROM api_tokens WHERE created_by = ? AND revoked_at IS NULL", other.ID).Scan(ctx, &live); err != nil || live != 1 {
		t.Fatalf("other user's live tokens = %d, %v; want 1", live, err)
	}
}
