package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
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

// TestVerify_TenantSoftDeleted is session.Store's counterpart to
// internal/auth/postgres's TestVerifyToken_TenantSoftDeleted: a session
// against a since-soft-deleted tenant self-invalidates on its next
// Verify, via the same live tenants join Verify already uses to pick up
// a role change on the very next request.
func TestVerify_TenantSoftDeleted(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	sessionStore := sessionpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	plaintext, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "test-agent", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := sessionStore.Verify(ctx, plaintext); err != nil {
		t.Fatalf("Verify (before delete): %v", err)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}

	if _, err := sessionStore.Verify(ctx, plaintext); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("Verify (after tenant soft-delete): got %v, want session.ErrInvalidSession", err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// TestLastSeenForUsers covers: a user with a live session comes back
// with a recent time; a user who never had one is simply absent from
// the map (not a zero time.Time); a since-revoked session's activity
// still counts (last-active means "ever," not "currently logged in");
// and the lookup is scoped to tenantID, not global across tenants.
func TestLastSeenForUsers(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	sessionStore := sessionpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	otherTenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Other", uniqueSlug("other-tenant"))
	if err != nil {
		t.Fatalf("CreateTenant (other): %v", err)
	}

	active, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("active")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (active): %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, active.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership (active): %v", err)
	}
	revoked, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("revoked")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (revoked): %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, revoked.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership (revoked): %v", err)
	}
	never, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("never")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (never): %v", err)
	}
	// A session in a *different* tenant for the same active user — must
	// not leak into otherTenant's own lookup below.
	crossTenantUser, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("cross")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser (cross-tenant): %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, crossTenantUser.ID, otherTenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership (cross-tenant): %v", err)
	}

	activePlaintext, _, err := sessionStore.Create(ctx, active.ID, tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (active): %v", err)
	}
	if _, err := sessionStore.Verify(ctx, activePlaintext); err != nil {
		t.Fatalf("Verify (active): %v", err)
	}

	revokedPlaintext, _, err := sessionStore.Create(ctx, revoked.ID, tenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (revoked): %v", err)
	}
	if _, err := sessionStore.Verify(ctx, revokedPlaintext); err != nil {
		t.Fatalf("Verify (revoked): %v", err)
	}
	if err := sessionStore.Revoke(ctx, revokedPlaintext); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	crossPlaintext, _, err := sessionStore.Create(ctx, crossTenantUser.ID, otherTenant.ID, "ua", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create (cross-tenant): %v", err)
	}
	if _, err := sessionStore.Verify(ctx, crossPlaintext); err != nil {
		t.Fatalf("Verify (cross-tenant): %v", err)
	}

	before := time.Now().Add(-time.Minute)
	got, err := sessionStore.LastSeenForUsers(ctx, tenant.ID, []string{active.ID, revoked.ID, never.ID})
	if err != nil {
		t.Fatalf("LastSeenForUsers: %v", err)
	}

	if seen, ok := got[active.ID]; !ok || seen.Before(before) {
		t.Errorf("active user: got %v, ok=%v; want a recent time", seen, ok)
	}
	if seen, ok := got[revoked.ID]; !ok || seen.Before(before) {
		t.Errorf("revoked user: got %v, ok=%v; want a recent time (revocation doesn't erase past activity)", seen, ok)
	}
	if seen, ok := got[never.ID]; ok {
		t.Errorf("never-seen user: got %v, want absent from the map entirely", seen)
	}
	if _, ok := got[crossTenantUser.ID]; ok {
		t.Errorf("cross-tenant user wasn't even in the request, but somehow came back")
	}

	// otherTenant's own lookup for the same crossTenantUser.ID must see
	// their activity there — this isn't a global, unscoped index.
	gotOther, err := sessionStore.LastSeenForUsers(ctx, otherTenant.ID, []string{crossTenantUser.ID})
	if err != nil {
		t.Fatalf("LastSeenForUsers (other tenant): %v", err)
	}
	if _, ok := gotOther[crossTenantUser.ID]; !ok {
		t.Errorf("cross-tenant user: want present when queried under their own tenant")
	}

	// The same user id queried under `tenant` (where they hold no
	// session at all) must not pick up their otherTenant activity.
	gotWrongTenant, err := sessionStore.LastSeenForUsers(ctx, tenant.ID, []string{crossTenantUser.ID})
	if err != nil {
		t.Fatalf("LastSeenForUsers (wrong tenant): %v", err)
	}
	if _, ok := gotWrongTenant[crossTenantUser.ID]; ok {
		t.Errorf("cross-tenant user: want absent when queried under a tenant they have no session in")
	}
}

// TestCreate_IP covers the inet column: valid IPv4/IPv6 addresses round-trip,
// an unknown address is stored as NULL, and a malformed one is rejected by
// Postgres rather than stored.
func TestCreate_IP(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	tenancyStore := tenancypg.New(database, rbacpg.New(database))
	sessionStore := sessionpg.New(database)

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, uniqueSlug("ip")+"@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	for _, ip := range []string{"203.0.113.7", "2001:db8::1", ""} {
		_, created, err := sessionStore.Create(ctx, user.ID, tenant.ID, "ua", ip, time.Hour, time.Hour, time.Time{})
		if err != nil {
			t.Fatalf("Create(%q): %v", ip, err)
		}
		if created.IP != ip {
			t.Errorf("Create(%q) returned IP %q", ip, created.IP)
		}
	}

	listed, err := sessionStore.ListSessionsForUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListSessionsForUser: %v", err)
	}
	got := map[string]bool{}
	for _, s := range listed {
		got[s.IP] = true
	}
	for _, ip := range []string{"203.0.113.7", "2001:db8::1", ""} {
		if !got[ip] {
			t.Errorf("listed sessions %v are missing IP %q", got, ip)
		}
	}

	var nulls int
	if err := database.NewSelect().Table("sessions").ColumnExpr("count(*)").
		Where("user_id = ?", user.ID).Where("ip IS NULL").Scan(ctx, &nulls); err != nil {
		t.Fatalf("count NULL ips: %v", err)
	}
	if nulls != 1 {
		t.Errorf("sessions with a NULL ip = %d, want 1 (the unknown address)", nulls)
	}

	for _, bad := range []string{"not-an-ip", "300.1.1.1", "1.2.3"} {
		if _, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "ua", bad, time.Hour, time.Hour, time.Time{}); err == nil {
			t.Errorf("Create(%q) succeeded, want Postgres to reject a malformed address", bad)
		}
	}
}
