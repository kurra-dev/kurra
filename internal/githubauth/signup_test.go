package githubauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// signupTenancy embeds fakeTenancy (satisfying tenancy.Store) but
// records what CreateTenant/CreateUser/AddMembership were actually
// called with — enough to assert CompleteOnboarding's sequence without
// a real Postgres-backed store.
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

// tokenFromRedirect extracts the ?token= query param from a 302's
// Location header — every onboarding/select-organization redirect below
// carries the identity forward this way rather than a session, since
// there's no session yet at this point in the flow.
func tokenFromRedirect(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	loc := rec.Result().Header.Get("Location") //nolint:bodyclose // httptest.ResponseRecorder, no real body to close
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("parse Location %q: %v", loc, err)
	}
	token := u.Query().Get("token")
	if token == "" {
		t.Fatalf("Location %q carries no token", loc)
	}
	return token
}

// TestCallbackHandler_SelfSignupRedirectsToOnboarding confirms a
// brand-new GitHub account, with AllowSignup set and no DefaultTenantID
// configured, no longer auto-creates an organization — it redirects to
// the onboarding screen with a signed token, and does not touch
// Org/Tenancy at all until that token is redeemed (see
// TestCompleteOnboarding_FreshSignup below).
func TestCallbackHandler_SelfSignupRedirectsToOnboarding(t *testing.T) {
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
	loc := rec.Result().Header.Get("Location") //nolint:bodyclose
	if !strings.HasPrefix(loc, "/dashboard/onboarding?token=") {
		t.Fatalf("Location = %q, want the onboarding screen", loc)
	}

	if orgFake.createdName != "" || orgFake.createdSlug != "" {
		t.Fatalf("CreateOrganization was called (name=%q slug=%q) — onboarding should defer this until the form is submitted", orgFake.createdName, orgFake.createdSlug)
	}
	if store.identity != nil {
		t.Fatalf("CreateIdentity was called — onboarding should defer this until the form is submitted")
	}

	token := tokenFromRedirect(t, rec)
	parsed, err := PeekOnboardingToken(token)
	if err != nil {
		t.Fatalf("PeekOnboardingToken: %v", err)
	}
	if parsed.Subject != "42" || parsed.Login != "octocat" || parsed.Email != "person@example.com" {
		t.Fatalf("token = %+v, want the fetched GitHub identity", parsed)
	}
	if parsed.ExistingUserID != "" {
		t.Fatalf("ExistingUserID = %q, want empty for a brand-new identity", parsed.ExistingUserID)
	}
}

// TestCompleteOnboarding_FreshSignup confirms CompleteOnboarding's full
// sequence for a brand-new identity (ExistingUserID empty): Organization
// + Tenant + User + admin Membership + Identity, using the
// operator-typed names rather than anything derived from the GitHub
// profile.
func TestCompleteOnboarding_FreshSignup(t *testing.T) {
	store := &profileStore{}
	tenancyFake := &signupTenancy{}
	orgFake := &signupOrg{}
	h := &Handler{Store: store, Tenancy: tenancyFake, Org: orgFake}

	token := OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat", Name: "The Octocat"}
	userID, tenantID, err := h.CompleteOnboarding(context.Background(), token, "Acme Corp", "Production")
	if err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	if orgFake.createdName != "Acme Corp" {
		t.Fatalf("organization name = %q, want the operator-typed name", orgFake.createdName)
	}
	if tenancyFake.createdTenant.Name != "Production" || tenancyFake.createdTenant.OrganizationID != "new-org" {
		t.Fatalf("tenant = %+v, want Production under new-org", tenancyFake.createdTenant)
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
	if userID != "new-user" || tenantID != "new-tenant" {
		t.Fatalf("CompleteOnboarding returned (%q, %q), want (new-user, new-tenant)", userID, tenantID)
	}
}

// TestCompleteOnboarding_AdditionalOrgForExistingUser confirms the
// "+ Create a new organization" path (ExistingUserID set): Organization
// + Tenant + Membership only — no second User or Identity for the same
// GitHub subject.
func TestCompleteOnboarding_AdditionalOrgForExistingUser(t *testing.T) {
	store := &profileStore{}
	tenancyFake := &signupTenancy{}
	orgFake := &signupOrg{}
	h := &Handler{Store: store, Tenancy: tenancyFake, Org: orgFake}

	token := OnboardingToken{Subject: "42", Login: "octocat", ExistingUserID: "existing-user-1"}
	userID, tenantID, err := h.CompleteOnboarding(context.Background(), token, "Widget Co", "Production")
	if err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	if orgFake.createdName != "Widget Co" {
		t.Fatalf("organization name = %q, want Widget Co", orgFake.createdName)
	}
	if tenancyFake.createdUser.ID != "" {
		t.Fatalf("CreateUser was called (%+v) — an existing identity should reuse its own user, never create a second one", tenancyFake.createdUser)
	}
	if store.identity != nil {
		t.Fatalf("CreateIdentity was called — a second Identity row for the same GitHub subject would violate its 1:1 key")
	}
	if tenancyFake.membershipUserID != "existing-user-1" || tenancyFake.membershipRole != tenancy.RoleAdmin {
		t.Fatalf("membership = (user %q, role %q), want (existing-user-1, admin)", tenancyFake.membershipUserID, tenancyFake.membershipRole)
	}
	if userID != "existing-user-1" || tenantID != tenancyFake.createdTenant.ID {
		t.Fatalf("CompleteOnboarding returned (%q, %q), want (existing-user-1, %q)", userID, tenantID, tenancyFake.createdTenant.ID)
	}
}

// TestOnboardingToken_SingleUse confirms a token can't be redeemed
// twice — ParseAndConsumeOnboardingToken succeeds once, then fails.
func TestOnboardingToken_SingleUse(t *testing.T) {
	token := SignOnboardingToken(OnboardingToken{Subject: "42", Login: "octocat"})

	if _, err := ParseAndConsumeOnboardingToken(token); err != nil {
		t.Fatalf("first ParseAndConsumeOnboardingToken: %v", err)
	}
	if _, err := ParseAndConsumeOnboardingToken(token); err == nil {
		t.Fatal("second ParseAndConsumeOnboardingToken succeeded, want an already-used error")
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

// multiOrgTenancy embeds fakeTenancy but reports 2 organizations for
// any userID whose GetUser call resolves to knownUserID — enough to
// exercise provision's select-organization branch without a real
// Postgres membership join.
type multiOrgTenancy struct {
	fakeTenancy
	knownUserID  string
	knownTenant  tenancy.Tenant
	orgsReturned tenancy.OrganizationPage
	tenantsInOrg map[string]tenancy.TenantPage // organizationID -> tenants userID has membership in
}

func (m *multiOrgTenancy) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	if id != m.knownUserID {
		return tenancy.User{}, ErrNotFound
	}
	return tenancy.User{ID: id, TenantID: m.knownTenant.ID}, nil
}

func (m *multiOrgTenancy) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	if userID != m.knownUserID {
		return tenancy.OrganizationPage{}, nil
	}
	return m.orgsReturned, nil
}

func (m *multiOrgTenancy) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	if userID != m.knownUserID {
		return tenancy.TenantPage{}, nil
	}
	return m.tenantsInOrg[organizationID], nil
}

// TestCallbackHandler_MultiOrgRedirectsToSelectOrganization confirms a
// returning identity whose user has memberships in more than one
// organization gets redirected to the select-organization screen
// instead of silently signing into one.
func TestCallbackHandler_MultiOrgRedirectsToSelectOrganization(t *testing.T) {
	github := newSignupTestGitHub(t)

	store := &profileStore{identity: &Identity{ExternalSubject: "42", TenancyUserID: "u1"}}
	tenancyFake := &multiOrgTenancy{
		knownUserID: "u1",
		knownTenant: tenancy.Tenant{ID: "t1"},
		orgsReturned: tenancy.OrganizationPage{Records: []org.Organization{
			{ID: "org-1", Name: "Acme Corp"},
			{ID: "org-2", Name: "Widget Co"},
		}},
	}
	h := &Handler{
		Store:    store,
		Tenancy:  tenancyFake,
		Org:      &signupOrg{},
		Sessions: fakeSessions{},
		Config:   Config{ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1"},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (body: %s)", rec.Code, rec.Body.String())
	}
	loc := rec.Result().Header.Get("Location") //nolint:bodyclose
	if !strings.HasPrefix(loc, "/dashboard/select-organization?token=") {
		t.Fatalf("Location = %q, want the select-organization screen", loc)
	}

	token := tokenFromRedirect(t, rec)
	parsed, err := PeekSelectOrganizationToken(token)
	if err != nil {
		t.Fatalf("PeekSelectOrganizationToken: %v", err)
	}
	if parsed.UserID != "u1" || parsed.Subject != "42" {
		t.Fatalf("token = %+v, want UserID=u1 Subject=42", parsed)
	}
}

// TestCompleteSelectOrganization confirms it signs into a tenant the
// token's user actually has membership in within the chosen
// organization, and rejects an organization the client claims but the
// server can't verify.
func TestCompleteSelectOrganization(t *testing.T) {
	tenancyFake := &multiOrgTenancy{
		knownUserID: "u1",
		tenantsInOrg: map[string]tenancy.TenantPage{
			"org-1": {Records: []tenancy.Tenant{{ID: "t1", OrganizationID: "org-1"}}},
		},
	}
	h := &Handler{Tenancy: tenancyFake}

	token := SelectOrganizationToken{UserID: "u1", Subject: "42"}

	tenantID, err := h.CompleteSelectOrganization(context.Background(), token, "org-1")
	if err != nil {
		t.Fatalf("CompleteSelectOrganization: %v", err)
	}
	if tenantID != "t1" {
		t.Fatalf("tenantID = %q, want t1", tenantID)
	}

	// org-2 was never in tenantsInOrg for this user — the client
	// claiming it should fail closed, not sign in somewhere unverified.
	if _, err := h.CompleteSelectOrganization(context.Background(), token, "org-2"); err == nil {
		t.Fatal("CompleteSelectOrganization succeeded for an organization the user has no membership in, want an error")
	}
}

// TestSelectOrganizationToken_SingleUse mirrors
// TestOnboardingToken_SingleUse for the select-organization token.
func TestSelectOrganizationToken_SingleUse(t *testing.T) {
	token := SignSelectOrganizationToken(SelectOrganizationToken{UserID: "u1", Subject: "42"})

	if _, err := ParseAndConsumeSelectOrganizationToken(token); err != nil {
		t.Fatalf("first ParseAndConsumeSelectOrganizationToken: %v", err)
	}
	if _, err := ParseAndConsumeSelectOrganizationToken(token); err == nil {
		t.Fatal("second ParseAndConsumeSelectOrganizationToken succeeded, want an already-used error")
	}
}
