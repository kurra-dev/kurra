package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Plan limits live in code and a license, so no row may carry one.
func TestSchema_HoldsNoLimitColumns(t *testing.T) {
	_, _, database := connectAndMigrateDB(t)

	var found []string
	err := database.NewRaw(`SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND ((table_name = 'organizations' AND column_name IN ('max_tenants', 'max_members'))
		    OR (table_name = 'tenants' AND column_name = 'max_upstreams'))`).Scan(context.Background(), &found)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Fatalf("limit columns still in the schema: %v", found)
	}
}

func TestCreateTenantWithinLimit_RefusesAtLimit(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	o, err := orgStore.CreateOrganization(ctx, "Limited")
	if err != nil {
		t.Fatal(err)
	}

	first, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "One", uniqueSlug("lim"), tenancy.TenantLimits{Organization: 2})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "Two", uniqueSlug("lim"), tenancy.TenantLimits{Organization: 2}); err != nil {
		t.Fatalf("second: %v", err)
	}
	var le *planlimit.Error
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "Three", uniqueSlug("lim"), tenancy.TenantLimits{Organization: 2}); !errors.As(err, &le) || le.Limit != 2 || le.Used != 2 || le.Resource != planlimit.Tenants {
		t.Fatalf("third: %v, want *planlimit.Error{tenants, 2 of 2}", err)
	}

	// A removed tenant frees its slot; the limit is checked before the slug.
	if err := tenancyStore.DeleteTenant(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "Three", uniqueSlug("lim"), tenancy.TenantLimits{Organization: 2}); err != nil {
		t.Fatalf("after removal: %v", err)
	}

	// 0 is unlimited.
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "Four", uniqueSlug("lim"), tenancy.TenantLimits{}); err != nil {
		t.Fatalf("unlimited: %v", err)
	}
}

func TestCreateTenantWithinLimit_SlugTakenStillReported(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	o, err := orgStore.CreateOrganization(ctx, "Slugs")
	if err != nil {
		t.Fatal(err)
	}
	slug := uniqueSlug("taken")
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "One", slug, tenancy.TenantLimits{Organization: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "Two", slug, tenancy.TenantLimits{Organization: 5}); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("duplicate slug: %v, want ErrSlugTaken", err)
	}
}

func TestRestoreTenantWithinLimit_RefusedWhenFull(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	o, err := orgStore.CreateOrganization(ctx, "Restore")
	if err != nil {
		t.Fatal(err)
	}
	removed, err := tenancyStore.CreateTenant(ctx, o.ID, "Gone", uniqueSlug("gone"))
	if err != nil {
		t.Fatal(err)
	}
	if err := tenancyStore.DeleteTenant(ctx, removed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, o.ID, "Live", uniqueSlug("live")); err != nil {
		t.Fatal(err)
	}

	var le *planlimit.Error
	if _, err := tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, removed.ID, tenancy.TenantLimits{Organization: 1}); !errors.As(err, &le) || le.Limit != 1 || le.Used != 1 {
		t.Fatalf("full: %v, want *planlimit.Error 1 of 1", err)
	}
	// The limit is checked before the tenant is looked up.
	if _, err := tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, "00000000-0000-0000-0000-000000000000", tenancy.TenantLimits{Organization: 1}); !errors.As(err, &le) {
		t.Fatalf("full, unknown id: %v, want *planlimit.Error", err)
	}
	if _, err := tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, removed.ID, tenancy.TenantLimits{Organization: 2}); err != nil {
		t.Fatalf("with room: %v", err)
	}
}

// One slot, one create and one restore at once: exactly one wins.
func TestCreateAndRestoreTenantRace(t *testing.T) {
	orgStore, tenancyStore, database := connectAndMigrateDB(t)
	database.SetMaxOpenConns(20)
	ctx := context.Background()

	for i := 0; i < 20; i++ {
		o, err := orgStore.CreateOrganization(ctx, "Race")
		if err != nil {
			t.Fatal(err)
		}
		removed, err := tenancyStore.CreateTenant(ctx, o.ID, "Gone", uniqueSlug("gone"))
		if err != nil {
			t.Fatal(err)
		}
		if err := tenancyStore.DeleteTenant(ctx, removed.ID); err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = tenancyStore.CreateTenantWithinLimit(ctx, o.ID, "New", uniqueSlug("new"), tenancy.TenantLimits{Organization: 1})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = tenancyStore.RestoreTenantWithinLimit(ctx, o.ID, removed.ID, tenancy.TenantLimits{Organization: 1})
		}()
		close(start)
		wg.Wait()

		won, full := 0, 0
		for _, err := range errs {
			var le *planlimit.Error
			switch {
			case err == nil:
				won++
			case errors.As(err, &le):
				full++
			default:
				t.Fatalf("iteration %d: %v", i, err)
			}
		}
		if won != 1 || full != 1 {
			t.Fatalf("iteration %d: %d won, %d refused (%v), want 1 and 1", i, won, full, errs)
		}
	}
}

// The seat transaction must never need a second connection: role resolution
// happens before it opens, so a pool of one still completes.
func TestCreateInviteWithinLimit_NoSecondConnection(t *testing.T) {
	e := newMembersEnv(t)
	orgID, tenantID := e.orgAndTenant(t)
	e.db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := e.tenancy.CreateInviteWithinLimit(ctx, orgID, tenantID, "octo", tenancy.RoleReader, "", 5); err != nil {
		t.Fatalf("CreateInviteWithinLimit with a pool of one: %v", err)
	}
}
