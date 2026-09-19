package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// TestVerifyToken_TenantSoftDeleted confirms the auth-invalidation half
// of soft-delete (see the architecture doc's "Extending kurra"/the
// Organization/Tenant CRUD plan): VerifyToken's live join against
// tenants makes a token issued against a since-soft-deleted tenant
// invalid on its very next use, with no separate revocation sweep.
func TestVerifyToken_TenantSoftDeleted(t *testing.T) {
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
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	token, err := tokenStore.CreateToken(ctx, tenant.ID, "ci", tenancy.RoleAdmin, "")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); err != nil {
		t.Fatalf("VerifyToken (before delete): %v", err)
	}

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteTenant: %v", err)
	}

	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("VerifyToken (after tenant soft-delete): got %v, want auth.ErrInvalidToken", err)
	}
}

// TestListTokens_Pagination confirms ListTokens's keyset cursor walks a
// tenant's tokens without gaps or duplicates across page boundaries, and
// that a garbage cursor is rejected as ErrInvalidCursor rather than
// reaching Postgres as a raw value.
func TestListTokens_Pagination(t *testing.T) {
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
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListTokens (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		tok, err := tokenStore.CreateToken(ctx, tenant.ID, "token-"+strconv.Itoa(i), tenancy.RoleMember, "")
		if err != nil {
			t.Fatalf("CreateToken %d: %v", i, err)
		}
		created[i] = tok.ID
	}

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListTokens page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListTokens page %d: empty page with HasMore=true", page)
		}
		for _, tok := range got.Records {
			walked = append(walked, tok.ID)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListTokens: walked more pages than tokens exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d tokens across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, id := range walked {
		if seen[id] {
			t.Fatalf("token %q appeared twice across pages — keyset cursor produced a duplicate", id)
		}
		seen[id] = true
	}
	for _, id := range created {
		if !seen[id] {
			t.Fatalf("token %q created but never returned by any page", id)
		}
	}

	if _, err := tokenStore.ListTokens(ctx, tenant.ID, auth.TokenListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListTokens (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
