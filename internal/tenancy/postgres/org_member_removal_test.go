package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Two tenants removing an organization owner at once must not both succeed:
// each would count the other tenant's membership as the one that remains, and
// the owner would be left with an organization role but no tenant to sign in
// through.
func TestRemoveMemberKeepingOrgRoles_ConcurrentRemovalsKeepOneTenant(t *testing.T) {
	e := newMembersEnv(t)
	ctx := context.Background()

	for round := range 15 {
		orgID, a := e.orgAndTenant(t)
		b := e.tenantIn(t, orgID)
		for _, tenantID := range []string{a, b} {
			e.add(t, orgID, tenantID, "admin-"+tenantID+"@example.com", tenancy.RoleAdmin)
		}
		owner := e.add(t, orgID, a, "owner@example.com", tenancy.RoleReader)
		e.add(t, orgID, b, "owner@example.com", tenancy.RoleReader)
		e.exec(t, "INSERT INTO org_memberships (user_id, organization_id, role, created_at) VALUES (?, ?, 'owner', now())", owner.ID, orgID)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, tenantID := range []string{a, b} {
			wg.Go(func() {
				<-start
				_, errs[i] = e.tenancy.RemoveMemberKeepingOrgRoles(ctx, tenantID, owner.ID)
			})
		}
		close(start)
		wg.Wait()

		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, tenancy.ErrLastOrgTenant):
			default:
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}
		var left int
		if err := e.db.NewRaw("SELECT count(*) FROM memberships WHERE user_id = ?", owner.ID).Scan(ctx, &left); err != nil {
			t.Fatal(err)
		}
		if ok != 1 || left != 1 {
			t.Fatalf("round %d: %d of 2 removals succeeded (%v) and %d memberships remain, want 1 and 1", round, ok, errs, left)
		}
	}
}
