package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type lifetimeTenants struct {
	tenancy.Store
	settings map[string]any
}

func (f lifetimeTenants) GetTenant(context.Context, string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: "t1", OrganizationID: "o1", Settings: f.settings}, nil
}

type lifetimeOrgs struct {
	org.Store
	settings map[string]any
}

func (f lifetimeOrgs) GetOrganization(context.Context, string) (org.Organization, error) {
	return org.Organization{ID: "o1", Settings: f.settings}, nil
}

// plainTokenStore mints non-expiring tokens only (no auth.TokenExpirer).
type plainTokenStore struct{ fakeMyTokenStore }

// expiringTokenStore additionally implements auth.TokenExpirer.
type expiringTokenStore struct {
	fakeMyTokenStore
	expiresAt *time.Time
}

func (f *expiringTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (auth.Token, error) {
	f.expiresAt = &expiresAt
	tok, err := f.CreateToken(ctx, tenantID, name, role, createdBy)
	tok.ExpiresAt = &expiresAt
	return tok, err
}

func lifetimeDeps(tokens auth.TokenStore, tenantSettings, orgSettings map[string]any) Deps {
	return Deps{
		Tokens:  tokens,
		Tenancy: lifetimeTenants{settings: tenantSettings},
		Org:     lifetimeOrgs{settings: orgSettings},
	}
}

func TestIssueUserToken_NoPolicy_NeverExpires(t *testing.T) {
	store := &expiringTokenStore{}
	tok, err := issueUserToken(context.Background(), lifetimeDeps(store, nil, nil), "t1", "n", tenancy.RoleMember, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt != nil || store.expiresAt != nil {
		t.Fatal("no policy must mint a non-expiring token")
	}
}

func TestIssueUserToken_OrgPolicy_SetsExpiry(t *testing.T) {
	store := &expiringTokenStore{}
	deps := lifetimeDeps(store, nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	before := time.Now()
	tok, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RoleMember, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt == nil {
		t.Fatal("policy set: token must expire")
	}
	want := before.Add(30 * 24 * time.Hour)
	if d := tok.ExpiresAt.Sub(want); d < 0 || d > time.Minute {
		t.Fatalf("expires_at off by %v", d)
	}
}

func TestIssueUserToken_TenantLowerThanOrg(t *testing.T) {
	store := &expiringTokenStore{}
	deps := lifetimeDeps(store,
		map[string]any{tenancy.TokenMaxLifetimeDaysKey: 7.0},
		map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	tok, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RoleMember, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(*tok.ExpiresAt) > 7*24*time.Hour {
		t.Fatalf("tenant's lower value must win, expires %v", tok.ExpiresAt)
	}
}

func TestIssueUserToken_PolicyButStoreCannotExpire_FailsClosed(t *testing.T) {
	store := &plainTokenStore{}
	deps := lifetimeDeps(store, nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	if _, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RoleMember, "u1"); err == nil {
		t.Fatal("must not mint a non-expiring token under a policy")
	}
	if len(store.tokens) != 0 {
		t.Fatal("no token may be created")
	}
}

func TestValidateTokenLifetimeSetting(t *testing.T) {
	k := tenancy.TokenMaxLifetimeDaysKey
	orgCeiling := map[string]any{k: 30.0}
	cases := []struct {
		name     string
		tenantID string
		settings map[string]any
		want     bool
	}{
		{"unset", "t1", map[string]any{}, true},
		{"tenant below ceiling", "t1", map[string]any{k: 14.0}, true},
		{"tenant at ceiling", "t1", map[string]any{k: 30.0}, true},
		{"tenant above ceiling", "t1", map[string]any{k: 60.0}, false},
		{"invalid value on tenant", "t1", map[string]any{k: "x"}, false},
		{"invalid value on org", "", map[string]any{k: -1.0}, false},
		{"org sets any positive value", "", map[string]any{k: 365.0}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/", nil)
			deps := lifetimeDeps(&expiringTokenStore{}, nil, orgCeiling)
			if got := validateTokenLifetimeSetting(c, deps, tc.tenantID, tc.settings); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if !tc.want && rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
		})
	}
}
