package db_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/therealgambo/cachegate/internal/auth"
	authpg "github.com/therealgambo/cachegate/internal/auth/postgres"
	"github.com/therealgambo/cachegate/internal/db"
	"github.com/therealgambo/cachegate/internal/tenancy"
	tenancypg "github.com/therealgambo/cachegate/internal/tenancy/postgres"
	usagepg "github.com/therealgambo/cachegate/internal/usage/postgres"
)

// TestPlatformIntegration exercises the migrated schema plus the
// tenancy/auth/usage stores together against a real PostgreSQL database.
// Skipped unless CACHEGATE_TEST_DATABASE_URL is set — see
// deploy/docker-compose.dev.yml for a local instance to point it at.
func TestPlatformIntegration(t *testing.T) {
	dsn := os.Getenv("CACHEGATE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CACHEGATE_TEST_DATABASE_URL not set")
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

	tenancyStore := tenancypg.New(database)
	tokenStore := authpg.New(database)
	usageStore := usagepg.New(database)

	tenant, err := tenancyStore.CreateTenant(ctx, "Acme", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	project, err := tenancyStore.CreateProject(ctx, tenant.ID, "Default", "default")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, tenant.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if m, err := tenancyStore.GetMembership(ctx, user.ID, tenant.ID); err != nil || m.Role != tenancy.RoleAdmin {
		t.Fatalf("GetMembership: %v, %+v", err, m)
	}

	token, err := tokenStore.CreateToken(ctx, tenant.ID, project.ID, "ci", tenancy.RoleAdmin, user.ID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if token.Plaintext == "" {
		t.Fatal("expected a plaintext token")
	}

	principal, err := tokenStore.VerifyToken(ctx, token.Plaintext)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if principal.TenantID != tenant.ID || principal.ProjectID != project.ID || principal.Role != tenancy.RoleAdmin {
		t.Fatalf("unexpected principal: %+v", principal)
	}

	if err := tokenStore.RevokeToken(ctx, tenant.ID, token.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken after revoke, got %v", err)
	}

	if err := usageStore.RecordRequest(ctx, tenant.ID, project.ID, "npm", 1024, false); err != nil {
		t.Fatalf("RecordRequest (miss): %v", err)
	}
	if err := usageStore.RecordRequest(ctx, tenant.ID, project.ID, "npm", 512, true); err != nil {
		t.Fatalf("RecordRequest (hit): %v", err)
	}

	counters, err := usageStore.TenantUsage(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	if len(counters) != 1 {
		t.Fatalf("expected 1 ecosystem's counters, got %d: %+v", len(counters), counters)
	}
	c := counters[0]
	if c.Ecosystem != "npm" || c.RequestCount != 2 || c.CacheHitCount != 1 || c.BytesServed != 1536 {
		t.Fatalf("unexpected counters: %+v", c)
	}
}

func uniqueSlug() string {
	return "acme-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
