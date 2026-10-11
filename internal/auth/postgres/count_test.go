package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// CountTokens counts what ListTokens lists: live tokens of the tenant, not revoked ones and not another tenant's.
func TestCountTokens_MatchesWhatListTokensLists(t *testing.T) {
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
	tenancyStore := tenancypg.New(database, rbacStore)
	tokens := authpg.New(database, rbacStore)

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenantOf := func(name string) string {
		tn, err := tenancyStore.CreateTenant(ctx, organization.ID, name, uniqueSlug(name))
		if err != nil {
			t.Fatal(err)
		}
		return tn.ID
	}
	mine, other := tenantOf("mine"), tenantOf("other")

	count := func(tenantID string) int {
		t.Helper()
		n, err := tokens.CountTokens(ctx, tenantID)
		if err != nil {
			t.Fatalf("CountTokens: %v", err)
		}
		page, err := tokens.ListTokens(ctx, tenantID, auth.TokenListFilter{Limit: 100})
		if err != nil {
			t.Fatalf("ListTokens: %v", err)
		}
		if n != len(page.Records) {
			t.Fatalf("CountTokens = %d but ListTokens lists %d", n, len(page.Records))
		}
		return n
	}

	if n := count(mine); n != 0 {
		t.Fatalf("empty tenant counts %d", n)
	}
	var ids []string
	for i := range 3 {
		tok, err := tokens.CreateToken(ctx, mine, "token-"+strconv.Itoa(i), tenancy.RolePublisher, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tok.ID)
	}
	if _, err := tokens.CreateToken(ctx, other, "elsewhere", tenancy.RolePublisher, ""); err != nil {
		t.Fatal(err)
	}
	if n := count(mine); n != 3 {
		t.Fatalf("count = %d, want 3", n)
	}
	if err := tokens.RevokeToken(ctx, mine, ids[0]); err != nil {
		t.Fatal(err)
	}
	if n := count(mine); n != 2 {
		t.Fatalf("count after a revoke = %d, want 2", n)
	}
	if n := count(other); n != 1 {
		t.Fatalf("the other tenant counts %d, want 1", n)
	}
}
