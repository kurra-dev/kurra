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
