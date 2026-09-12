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

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, tenant.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	plaintext, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "test-agent", "127.0.0.1", time.Hour, time.Hour)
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
