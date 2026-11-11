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
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// Revoking a user's organization sessions (tenant "") ends those and only
// those: their tenant session keeps working. The fence is a stamp, so a
// session from before it never comes back, while one signed in afterwards
// works.
func TestOrganizationSessionFence(t *testing.T) {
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
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Fence "+time.Now().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "T", "fence-"+time.Now().Format("150405.000000000"))
	if err != nil {
		t.Fatal(err)
	}
	user, err := tenants.CreateUser(ctx, organization.ID, "fence@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenants.AddMembership(ctx, user.ID, tenant.ID, "reader"); err != nil {
		t.Fatal(err)
	}
	store := sessionpg.New(database)
	create := func(tenantID string) string {
		t.Helper()
		plaintext, _, err := store.Create(ctx, user.ID, tenantID, "test-agent", "", time.Hour, time.Hour, time.Time{})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return plaintext
	}
	orgSession, tenantSession := create(""), create(tenant.ID)

	time.Sleep(10 * time.Millisecond)
	if err := store.RevokeAllForUserInTenant(ctx, user.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Verify(ctx, orgSession); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("organization session after the fence = %v, want ErrInvalidSession", err)
	}
	if p, err := store.Verify(ctx, tenantSession); err != nil || p.TenantID != tenant.ID {
		t.Fatalf("tenant session after the organization fence = %+v, %v, want it untouched", p, err)
	}
	listed, err := store.ListSessionsForUser(ctx, user.ID)
	if err != nil || len(listed) != 1 || listed[0].TenantID != tenant.ID {
		t.Fatalf("ListSessionsForUser = %+v, %v, want only the tenant session", listed, err)
	}

	time.Sleep(10 * time.Millisecond)
	fresh := create("")
	if _, err := store.Verify(ctx, fresh); err != nil {
		t.Fatalf("an organization session signed in after the fence = %v", err)
	}
	if _, err := store.Verify(ctx, orgSession); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("the old organization session came back: %v", err)
	}
}

// A server bound to a login type refuses, and does not list, a session signed
// in under another one, whichever replica made it; a fresh sign-in works. An
// unbound server (several login types at once) accepts both.
func TestSessionLoginMethod(t *testing.T) {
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
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Method "+time.Now().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	user, err := tenancypg.New(database, rbacpg.New(database)).CreateUser(ctx, organization.ID, "method@example.com")
	if err != nil {
		t.Fatal(err)
	}
	bound := func(method string) *sessionpg.Store {
		s := sessionpg.New(database)
		s.RequireLoginMethod(method)
		return s
	}
	create := func(s *sessionpg.Store) string {
		t.Helper()
		plaintext, _, err := s.Create(ctx, user.ID, "", "test-agent", "", time.Hour, time.Hour, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return plaintext
	}
	github, oidc, unbound := bound("github"), bound("oidc"), sessionpg.New(database)

	old := create(github)
	if _, err := github.Verify(ctx, old); err != nil {
		t.Fatalf("a session under its own login type = %v", err)
	}
	if _, err := oidc.Verify(ctx, old); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("a github session on an oidc server = %v, want ErrInvalidSession", err)
	}
	if listed, err := oidc.ListSessionsForUser(ctx, user.ID); err != nil || len(listed) != 0 {
		t.Fatalf("an oidc server lists %+v, %v, want no github session", listed, err)
	}
	fresh := create(oidc)
	if _, err := oidc.Verify(ctx, fresh); err != nil {
		t.Fatalf("a fresh oidc session = %v", err)
	}
	for _, s := range []string{old, fresh} {
		if _, err := unbound.Verify(ctx, s); err != nil {
			t.Fatalf("an unbound server refused a session: %v", err)
		}
	}
}

// A session created with no tenant verifies to its user and organization with
// no tenant or role, and a user-wide revoke ends it.
func TestOrganizationSession(t *testing.T) {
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
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	user, err := tenancypg.New(database, rbacpg.New(database)).CreateUser(ctx, organization.ID, "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	store := sessionpg.New(database)

	plaintext, sess, err := store.Create(ctx, user.ID, "", "test-agent", "", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if sess.TenantID != "" {
		t.Fatalf("session tenant = %q, want none", sess.TenantID)
	}
	p, err := store.Verify(ctx, plaintext)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if p.UserID != user.ID || p.OrganizationID != organization.ID || p.TenantID != "" || p.RoleID != "" {
		t.Fatalf("principal = %+v", p)
	}
	listed, err := store.ListSessionsForUser(ctx, user.ID)
	if err != nil || len(listed) != 1 || listed[0].TenantID != "" {
		t.Fatalf("ListSessionsForUser = %+v, %v", listed, err)
	}

	time.Sleep(10 * time.Millisecond)
	if err := store.RevokeAllForUser(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Verify(ctx, plaintext); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("Verify after a user-wide revoke = %v, want ErrInvalidSession", err)
	}
}
