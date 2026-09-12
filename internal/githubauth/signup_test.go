package githubauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// signupTenancy embeds fakeTenancy (satisfying tenancy.Store) but
// records what CreateTenant/CreateUser/AddMembership were actually
// called with — enough to assert provisionNewOrganization's sequence
// without a real Postgres-backed store.
type signupTenancy struct {
	fakeTenancy

	createdTenant tenancy.Tenant

	createdUser tenancy.User

	membershipUserID   string
	membershipTenantID string
	membershipRole     tenancy.Role
}

func (s *signupTenancy) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	s.createdTenant = tenancy.Tenant{ID: "new-tenant", OrganizationID: organizationID, Name: name, Slug: slug}
	return s.createdTenant, nil
}

func (s *signupTenancy) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	s.createdUser = tenancy.User{ID: "new-user", TenantID: tenantID, Email: email}
	return s.createdUser, nil
}

func (s *signupTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	s.membershipUserID, s.membershipTenantID, s.membershipRole = userID, tenantID, role
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}

// signupOrg embeds fakeOrg but records what CreateOrganization was
// called with.
type signupOrg struct {
	fakeOrg

	createdName string
	createdSlug string
}

func (s *signupOrg) CreateOrganization(ctx context.Context, name, slug string) (org.Organization, error) {
	s.createdName, s.createdSlug = name, slug
	return org.Organization{ID: "new-org", Name: name, Slug: slug}, nil
}

// newSignupTestGitHub fakes GitHub's token exchange and /user endpoint
// for a single account, login "octocat".
func newSignupTestGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture, not a real credential
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Login: "octocat", Name: "The Octocat", Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func doCallback(t *testing.T, h *Handler) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)
	return rec
}

// TestCallbackHandler_SelfSignupCreatesNewOrganization confirms
// provisionNewOrganization's full sequence: a brand-new GitHub account,
// with AllowSignup set and no DefaultTenantID configured, gets its own
// Organization + Tenant + admin Membership + Identity, and signs in
// against the new tenant.
func TestCallbackHandler_SelfSignupCreatesNewOrganization(t *testing.T) {
	github := newSignupTestGitHub(t)

	store := &profileStore{}
	tenancyFake := &signupTenancy{}
	orgFake := &signupOrg{}
	h := &Handler{
		Store:    store,
		Tenancy:  tenancyFake,
		Org:      orgFake,
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", AllowSignup: true,
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (body: %s)", rec.Code, rec.Body.String())
	}

	if orgFake.createdName == "" || orgFake.createdSlug == "" {
		t.Fatalf("CreateOrganization not called as expected: name=%q slug=%q", orgFake.createdName, orgFake.createdSlug)
	}
	if orgFake.createdName != "The Octocat" {
		t.Fatalf("organization name = %q, want the GitHub profile's display name", orgFake.createdName)
	}
	if tenancyFake.createdTenant.OrganizationID != "new-org" {
		t.Fatalf("tenant created under organization %q, want %q", tenancyFake.createdTenant.OrganizationID, "new-org")
	}
	if tenancyFake.createdUser.TenantID != "new-tenant" {
		t.Fatalf("user created under tenant %q, want %q", tenancyFake.createdUser.TenantID, "new-tenant")
	}
	if tenancyFake.membershipRole != tenancy.RoleAdmin || tenancyFake.membershipTenantID != "new-tenant" {
		t.Fatalf("membership = (role %q, tenant %q), want (admin, new-tenant)", tenancyFake.membershipRole, tenancyFake.membershipTenantID)
	}
	if store.identity == nil || store.identity.TenancyUserID != "new-user" {
		t.Fatalf("identity = %+v, want one created for new-user", store.identity)
	}
}

// TestCallbackHandler_SignupDisabled confirms the fail-closed default
// case in provision: a brand-new account with neither DefaultTenantID
// nor AllowSignup set gets a clear 403, not a 500 or a silent signup.
func TestCallbackHandler_SignupDisabled(t *testing.T) {
	github := newSignupTestGitHub(t)

	h := &Handler{
		Store:    &profileStore{},
		Tenancy:  &signupTenancy{},
		Org:      &signupOrg{},
		Sessions: fakeSessions{},
		Config:   Config{ClientID: "gh-id", ClientSecret: "gh-secret"}, // neither set
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestCallbackHandler_DefaultTenantWinsOverAllowSignup confirms the
// documented precedence: when both DefaultTenantID and AllowSignup are
// set, a brand-new account still joins the fixed tenant — self-signup
// only kicks in when DefaultTenantID is left empty.
func TestCallbackHandler_DefaultTenantWinsOverAllowSignup(t *testing.T) {
	github := newSignupTestGitHub(t)

	tenancyFake := &signupTenancy{}
	orgFake := &signupOrg{}
	h := &Handler{
		Store:    &profileStore{},
		Tenancy:  tenancyFake,
		Org:      orgFake,
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret",
			DefaultTenantID: "t1", DefaultRole: tenancy.RoleMember, AllowSignup: true,
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (body: %s)", rec.Code, rec.Body.String())
	}

	if tenancyFake.createdUser.TenantID != "t1" {
		t.Fatalf("user created under tenant %q, want the fixed default %q", tenancyFake.createdUser.TenantID, "t1")
	}
	if orgFake.createdName != "" || orgFake.createdSlug != "" {
		t.Fatalf("CreateOrganization was called (name=%q slug=%q) — DefaultTenantID should have taken precedence over AllowSignup", orgFake.createdName, orgFake.createdSlug)
	}
}
