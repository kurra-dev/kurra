package githubauth

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// noTenantTenancy is a returning user's organization with no tenant
// membership left.
type noTenantTenancy struct{ fakeTenancy }

func (noTenantTenancy) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	return tenancy.User{ID: id, OrganizationID: "org1"}, nil
}
func (noTenantTenancy) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}

// A returning user with no tenant signs in to an organization session when
// they hold an organization role, and is refused when they hold none.
func TestProvision_ReturningUserWithoutTenant(t *testing.T) {
	acct := ghAccount{Subject: "42", Email: "o@example.org", Profile: Profile{Login: "octocat"}}
	for _, tc := range []struct {
		name     string
		role     tenancy.OrgRole
		wantErr  error
		wantUser string
	}{
		{"owner", tenancy.OrgRoleOwner, nil, "u1"},
		{"no organization role", "", ErrNoAccess, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{Store: existingStore{}, Tenancy: noTenantTenancy{}, Org: fakeOrg{}, Sessions: fakeSessions{}}
			h.OrgRole = func(ctx context.Context, userID, organizationID string) (tenancy.OrgRole, error) {
				if userID != "u1" || organizationID != "org1" {
					t.Fatalf("OrgRole(%q, %q)", userID, organizationID)
				}
				return tc.role, nil
			}
			userID, tenantID, err := h.provision(context.Background(), acct)
			if !errors.Is(err, tc.wantErr) || userID != tc.wantUser || tenantID != "" {
				t.Fatalf("provision = %q, %q, %v; want %q, no tenant, %v", userID, tenantID, err, tc.wantUser, tc.wantErr)
			}
		})
	}
}
