package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/session"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type fenceEnv struct {
	ctx      context.Context
	sessions *sessionpg.Store
	tenancy  *tenancypg.Store
	orgID    string
	tenant   tenancy.Tenant
	other    tenancy.Tenant
	user     tenancy.User
}

func newFenceEnv(t *testing.T) fenceEnv {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tenancyStore := tenancypg.New(database, rbacpg.New(database))
	orgStore := orgpg.New(database)
	sessionStore := sessionpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	other, err := tenancyStore.CreateTenant(ctx, organization.ID, "Other", uniqueSlug("other"))
	if err != nil {
		t.Fatalf("CreateTenant (other): %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	for _, tn := range []tenancy.Tenant{tenant, other} {
		if _, err := tenancyStore.AddMembership(ctx, user.ID, tn.ID, tenancy.RoleAdmin); err != nil {
			t.Fatalf("AddMembership: %v", err)
		}
	}
	return fenceEnv{ctx: ctx, sessions: sessionStore, tenancy: tenancyStore, orgID: organization.ID, tenant: tenant, other: other, user: user}
}

// A session created during (or after) a user-wide revoke, carrying a lineage
// no newer than the revoke, is fenced on its next Verify — the revoke is a
// fence, not a point-in-time sweep. A genuine fresh sign-in after the revoke
// (a now lineage) is not fenced. Regression guard for
// the 2026-10-19c security audit Findings 1 and 2.
func TestFence_RevokeAllForUserFencesAnOlderLineage(t *testing.T) {
	e := newFenceEnv(t)
	before := time.Now().Add(-time.Minute)

	if err := e.sessions.RevokeAllForUser(e.ctx, e.user.ID); err != nil {
		t.Fatalf("RevokeAllForUser: %v", err)
	}
	// A derived session whose lineage predates the revoke (the tenant-switch
	// race, an onboarding completion) lands unrevoked but must still be fenced.
	derived, _, err := e.sessions.Create(e.ctx, e.user.ID, e.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, before)
	if err != nil {
		t.Fatalf("Create (derived): %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, derived); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("Verify (fenced lineage): got %v, want ErrInvalidSession", err)
	}

	// A genuine fresh sign-in after the revoke has a now lineage and works.
	fresh, _, err := e.sessions.Create(e.ctx, e.user.ID, e.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (fresh): %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, fresh); err != nil {
		t.Fatalf("Verify (fresh re-login): %v", err)
	}
}

// A tenant-scoped revoke fences only the user's sessions in that tenant, never
// a live session they hold in a sibling tenant of the same organization.
func TestFence_RevokeInTenantDoesNotReachSiblingTenant(t *testing.T) {
	e := newFenceEnv(t)
	before := time.Now().Add(-time.Minute)

	inTenant, _, err := e.sessions.Create(e.ctx, e.user.ID, e.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, before)
	if err != nil {
		t.Fatalf("Create (tenant): %v", err)
	}
	inOther, _, err := e.sessions.Create(e.ctx, e.user.ID, e.other.ID, "ua", "127.0.0.1", time.Hour, time.Hour, before)
	if err != nil {
		t.Fatalf("Create (other): %v", err)
	}
	if err := e.sessions.RevokeAllForUserInTenant(e.ctx, e.user.ID, e.tenant.ID); err != nil {
		t.Fatalf("RevokeAllForUserInTenant: %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, inTenant); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("Verify (revoked tenant): got %v, want ErrInvalidSession", err)
	}
	if _, err := e.sessions.Verify(e.ctx, inOther); err != nil {
		t.Fatalf("Verify (sibling tenant must survive): %v", err)
	}
}

// RevokeAllForUserExcept leaves the exempt session live and ends the rest; it
// is a pure row-level revoke that never stamps the fence, so it cannot launder
// an older lineage back to life.
func TestFence_RevokeAllExceptKeepsTheExemptAndDoesNotStamp(t *testing.T) {
	e := newFenceEnv(t)

	keepRaw, keep, err := e.sessions.Create(e.ctx, e.user.ID, e.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (keep): %v", err)
	}
	otherRaw, _, err := e.sessions.Create(e.ctx, e.user.ID, e.tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (other): %v", err)
	}
	if err := e.sessions.RevokeAllForUserExcept(e.ctx, e.user.ID, keep.ID); err != nil {
		t.Fatalf("RevokeAllForUserExcept: %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, keepRaw); err != nil {
		t.Fatalf("Verify (exempt must survive): %v", err)
	}
	if _, err := e.sessions.Verify(e.ctx, otherRaw); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("Verify (non-exempt): got %v, want ErrInvalidSession", err)
	}
}
