package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// Only the unattributed token named BootstrapTokenName is marked as the
// bootstrap token; an unattributed token with another name is refused.
func TestVerifyToken_MarksOnlyTheBootstrapToken(t *testing.T) {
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
	tokenStore := authpg.New(database, rbacStore)

	created, err := tenancyStore.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name: "Acme", TenantName: "Acme", TenantSlug: uniqueSlug("tenant"), OwnerEmail: "owner@example.com",
	})
	if err != nil {
		t.Fatalf("ProvisionOrganization: %v", err)
	}
	tenantID := created.Tenant.ID

	cases := []struct {
		name, tokenName, createdBy string
		want, refused              bool
	}{
		{"bootstrap token", auth.BootstrapTokenName, "", true, false},
		{"attributed token with the bootstrap name", auth.BootstrapTokenName, created.Owner.ID, false, false},
		{"unattributed token with another name", "ci", "", false, true},
	}
	for _, tc := range cases {
		tok, err := tokenStore.CreateToken(ctx, tenantID, tc.tokenName, tenancy.RoleAdmin, tc.createdBy)
		if err != nil {
			t.Fatalf("%s: CreateToken: %v", tc.name, err)
		}
		p, err := tokenStore.VerifyToken(ctx, tok.Plaintext)
		if tc.refused {
			if !errors.Is(err, auth.ErrInvalidToken) {
				t.Errorf("%s: VerifyToken err = %v, want ErrInvalidToken", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: VerifyToken: %v", tc.name, err)
		}
		if p.BootstrapToken != tc.want {
			t.Errorf("%s: BootstrapToken = %v, want %v", tc.name, p.BootstrapToken, tc.want)
		}
	}
}
