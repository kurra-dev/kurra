package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// A tenant-only reservation binds its own tenant's mirrors and nothing else:
// a sibling tenant neither has its mirrors denied by it nor is stopped from
// reserving the same names, while organization-wide reservations still win.
func TestTenantOnlyReservationsBindOnlyTheirTenant(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	orgID := e.organization(t)
	t1, t2 := e.tenant(t, orgID), e.tenant(t, orgID)
	r1, r2 := e.hosted(t, t1, registries.Go), e.hosted(t, t2, registries.Go)

	local, err := e.rs.AddForTenant(ctx, t1, r1.ID, "github.com", "")
	if err != nil || !local.TenantOnly {
		t.Fatalf("AddForTenant = %+v, %v", local, err)
	}
	if got, err := e.rs.ListForOrgOf(ctx, t2, registries.Go); err != nil || len(got) != 0 {
		t.Fatalf("t2 is bound by t1's tenant-only reservation: %+v %v", got, err)
	}
	if got, err := e.rs.ListForOrgOf(ctx, t1, registries.Go); err != nil || len(got) != 1 {
		t.Fatalf("t1 is not bound by its own reservation: %+v %v", got, err)
	}
	if _, err := e.rs.AddForTenant(ctx, t2, r2.ID, "github.com", ""); err != nil {
		t.Fatalf("t2 reserving the same names for itself: %v", err)
	}

	// Organization-wide reservations still win over a tenant's own.
	wide, err := e.rs.Add(ctx, t1, r1.ID, "example.com", "")
	if err != nil || wide.TenantOnly {
		t.Fatalf("Add = %+v, %v", wide, err)
	}
	if _, err := e.rs.AddForTenant(ctx, t2, r2.ID, "example.com/acme", ""); !errors.Is(err, reservations.ErrOverlap) {
		t.Fatalf("tenant-only inside an organization-wide reservation: got %v, want ErrOverlap", err)
	}
	if got, err := e.rs.ListForOrgOf(ctx, t2, registries.Go); err != nil || len(got) != 2 {
		t.Fatalf("t2 binding = %+v %v, want its own and the organization-wide reservation", got, err)
	}
}
