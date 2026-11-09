package githubauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/oauthcode"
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

	// provisioned and owner record ProvisionOrganization: what it was
	// asked for and the user it made the organization's owner.
	provisioned tenancy.NewOrganization
	owner       string
}

func (s *signupTenancy) ProvisionOrganization(ctx context.Context, p tenancy.NewOrganization) (tenancy.ProvisionedOrganization, error) {
	s.provisioned = p
	o := org.Organization{ID: "new-org", Name: p.Name}
	t, _ := s.CreateTenant(ctx, o.ID, p.TenantName, p.TenantSlug)
	u, _ := s.CreateUser(ctx, o.ID, p.OwnerEmail)
	_, _ = s.AddMembership(ctx, u.ID, t.ID, tenancy.RoleAdmin)
	s.owner = u.ID
	return tenancy.ProvisionedOrganization{Organization: o, Tenant: t, Owner: u}, nil
}

func (s *signupTenancy) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	s.createdTenant = tenancy.Tenant{ID: "new-tenant", OrganizationID: organizationID, Name: name, Slug: slug}
	return s.createdTenant, nil
}

func (s *signupTenancy) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	s.createdUser = tenancy.User{ID: "new-user", OrganizationID: organizationID, Email: email}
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
}

func (s *signupOrg) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	s.createdName = name
	return org.Organization{ID: "new-org", Name: name}, nil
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

// tokenFromRedirect extracts the #token= fragment parameter from a 302's
// Location header — every onboarding/select-organization redirect below
// carries the identity forward this way rather than a session, since
// there's no session yet at this point in the flow. A fragment never
// reaches a server, proxy or log.
func tokenFromRedirect(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	loc := rec.Result().Header.Get("Location") //nolint:bodyclose // httptest.ResponseRecorder, no real body to close
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("parse Location %q: %v", loc, err)
	}
	if u.RawQuery != "" {
		t.Fatalf("Location %q carries a query string, want the token in the fragment only", loc)
	}
	frag, err := url.ParseQuery(u.Fragment)
	if err != nil {
		t.Fatalf("parse fragment of %q: %v", loc, err)
	}
	token := frag.Get("token")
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
	if !strings.HasPrefix(loc, "/dashboard/onboarding#token=") {
		t.Fatalf("Location = %q, want the onboarding screen", loc)
	}

	if orgFake.createdName != "" || tenancyFake.provisioned.Name != "" {
		t.Fatalf("an organization was created (name=%q/%q) — onboarding should defer this until the form is submitted", orgFake.createdName, tenancyFake.provisioned.Name)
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
	if parsed.IsAdditionalOrganization {
		t.Fatalf("IsAdditionalOrganization = %v, want false for a brand-new identity", parsed.IsAdditionalOrganization)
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
	h := &Handler{Store: store, Tenancy: tenancyFake, Org: orgFake, Config: Config{AllowSignup: true}}

	token := OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat", Name: "The Octocat"}
	userID, tenantID, err := h.CompleteOnboarding(context.Background(), token, "Acme Corp", "Production")
	if err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	if tenancyFake.provisioned.Name != "Acme Corp" {
		t.Fatalf("organization name = %q, want the operator-typed name", tenancyFake.provisioned.Name)
	}
	if tenancyFake.provisioned.OwnerEmail != "person@example.com" || tenancyFake.owner != "new-user" {
		t.Fatalf("owner = %q (email %q), want new-user made the organization's owner", tenancyFake.owner, tenancyFake.provisioned.OwnerEmail)
	}
	if tenancyFake.createdTenant.Name != "Production" || tenancyFake.createdTenant.OrganizationID != "new-org" {
		t.Fatalf("tenant = %+v, want Production under new-org", tenancyFake.createdTenant)
	}
	if tenancyFake.createdUser.OrganizationID != "new-org" {
		t.Fatalf("user created under organization %q, want %q", tenancyFake.createdUser.OrganizationID, "new-org")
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

// TestCompleteOnboarding_RefusedWhenSignupDisabled confirms a deployment
// that turned self-signup off creates no organization, for a first
// organization or an additional one.
func TestCompleteOnboarding_RefusedWhenSignupDisabled(t *testing.T) {
	for _, additional := range []bool{false, true} {
		tenancyFake := &signupTenancy{}
		orgFake := &signupOrg{}
		h := &Handler{Store: &profileStore{}, Tenancy: tenancyFake, Org: orgFake}

		token := OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat", IsAdditionalOrganization: additional}
		_, _, err := h.CompleteOnboarding(context.Background(), token, "Acme Corp", "Production")
		if !errors.Is(err, ErrSignupDisabled) {
			t.Fatalf("additional=%v: err = %v, want ErrSignupDisabled", additional, err)
		}
		if tenancyFake.provisioned.Name != "" {
			t.Fatalf("additional=%v: provisioned %q, want no organization", additional, tenancyFake.provisioned.Name)
		}
	}
}

// TestCompleteOnboarding_AdditionalOrgForExistingUser confirms the
// "+ Create a new organization" path (IsAdditionalOrganization set):
// CompleteOnboarding ALWAYS creates a brand-new, organization-scoped
// User (see tenancy.User's doc — a User is never shared across
// organizations, so there is no existing user_id to reuse here even for
// "add another org") — Organization + Tenant + a NEW User + Membership +
// Identity, exactly like the fresh-signup path above.
// IsAdditionalOrganization is audit-wording/display only.
func TestCompleteOnboarding_AdditionalOrgForExistingUser(t *testing.T) {
	store := &profileStore{}
	tenancyFake := &signupTenancy{}
	orgFake := &signupOrg{}
	h := &Handler{Store: store, Tenancy: tenancyFake, Org: orgFake, Config: Config{AllowSignup: true}}

	token := OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat", IsAdditionalOrganization: true}
	userID, tenantID, err := h.CompleteOnboarding(context.Background(), token, "Widget Co", "Production")
	if err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	if tenancyFake.provisioned.Name != "Widget Co" {
		t.Fatalf("organization name = %q, want Widget Co", tenancyFake.provisioned.Name)
	}
	if tenancyFake.owner != tenancyFake.createdUser.ID {
		t.Fatalf("owner = %q, want the new user %q", tenancyFake.owner, tenancyFake.createdUser.ID)
	}
	if tenancyFake.createdUser.ID == "" {
		t.Fatalf("CreateUser was not called — an additional organization must still get its own brand-new User row, never reuse one")
	}
	if tenancyFake.createdUser.OrganizationID != "new-org" {
		t.Fatalf("user created under organization %q, want %q", tenancyFake.createdUser.OrganizationID, "new-org")
	}
	if store.identity == nil || store.identity.TenancyUserID != tenancyFake.createdUser.ID {
		t.Fatalf("CreateIdentity was not called for the new user (token.Subject is non-empty here) — got %+v", store.identity)
	}
	if tenancyFake.membershipUserID != tenancyFake.createdUser.ID || tenancyFake.membershipRole != tenancy.RoleAdmin {
		t.Fatalf("membership = (user %q, role %q), want (%q, admin)", tenancyFake.membershipUserID, tenancyFake.membershipRole, tenancyFake.createdUser.ID)
	}
	if userID != tenancyFake.createdUser.ID {
		t.Fatalf("CompleteOnboarding returned userID %q, want the brand-new user id %q", userID, tenancyFake.createdUser.ID)
	}
	if tenantID != tenancyFake.createdTenant.ID {
		t.Fatalf("CompleteOnboarding returned tenantID %q, want %q", tenantID, tenancyFake.createdTenant.ID)
	}
}

// TestOnboardingToken_SingleUse confirms a token can't be redeemed
// twice — ParseAndConsumeOnboardingToken succeeds once, then fails.
func TestOnboardingToken_SingleUse(t *testing.T) {
	token := SignOnboardingToken(OnboardingToken{Subject: "42", Login: "octocat"})
	codes := oauthcode.NewMemory()
	ctx := context.Background()

	if _, err := ParseAndConsumeOnboardingToken(ctx, codes, token); err != nil {
		t.Fatalf("first ParseAndConsumeOnboardingToken: %v", err)
	}
	if _, err := ParseAndConsumeOnboardingToken(ctx, codes, token); !errors.Is(err, ErrTokenUsed) {
		t.Fatalf("second ParseAndConsumeOnboardingToken = %v, want ErrTokenUsed", err)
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

// TestCallbackHandler_JoinAdmittedAccountWinsOverAllowSignup confirms that a
// brand-new account the join policy admits joins the fixed tenant even when
// AllowSignup is also set; self-signup is only for accounts nothing admits.
func TestCallbackHandler_JoinAdmittedAccountWinsOverAllowSignup(t *testing.T) {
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
			DefaultTenantID: "t1", DefaultRole: tenancy.RolePublisher, AllowSignup: true, Join: JoinPolicy{Any: true},
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (body: %s)", rec.Code, rec.Body.String())
	}

	if tenancyFake.createdUser.OrganizationID != "org1" {
		t.Fatalf("user created under organization %q, want the fixed default tenant's org %q", tenancyFake.createdUser.OrganizationID, "org1")
	}
	if orgFake.createdName != "" {
		t.Fatalf("CreateOrganization was called (name=%q) — DefaultTenantID should have taken precedence over AllowSignup", orgFake.createdName)
	}
}

// claimTenancy is signupTenancy plus tenancy.OwnerClaimer, owned once the
// first claim lands.
type claimTenancy struct {
	signupTenancy
	owner string
}

func (s *claimTenancy) ClaimOrganizationOwner(ctx context.Context, tenantID, email string) (tenancy.User, bool, error) {
	if s.owner != "" {
		return tenancy.User{}, false, nil
	}
	s.owner = email
	return tenancy.User{ID: "owner-user", OrganizationID: "org1", Email: email}, true, nil
}

// While the organization has no owner, the first new GitHub account signs
// straight in as its owner; once it has one, the deployment is invite-only.
func TestCallbackHandler_FirstSignInClaimsTheOwner(t *testing.T) {
	github := newSignupTestGitHub(t)
	tenancyFake := &claimTenancy{}
	h := &Handler{
		Store:    &profileStore{},
		Tenancy:  tenancyFake,
		Org:      &signupOrg{},
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", OwnerClaimTenantID: "t1",
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := doCallback(t, h)
	if rec.Code != http.StatusFound || tenancyFake.owner != "person@example.com" {
		t.Fatalf("status = %d owner = %q, want 302 and the account claimed (body: %s)", rec.Code, tenancyFake.owner, rec.Body.String())
	}

	h.Store = &profileStore{}
	tenancyFake.owner = "someone-else@example.com"
	if rec := doCallback(t, h); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 once the organization has an owner (body: %s)", rec.Code, rec.Body.String())
	}
}

// multiIdentityStore is a githubauth.Store returning a fixed set of
// Identity rows for one externalSubject — one per organization it has
// ever been onboarded/invited into (see Identity's doc) — enough to
// exercise provision's select-organization branch (len(identities) > 1)
// without a real Postgres (external_subject, organization_id) query.
type multiIdentityStore struct {
	subject    string
	identities []Identity
	updates    []Profile
}

func (m *multiIdentityStore) ListIdentitiesBySubject(ctx context.Context, externalSubject string) ([]Identity, error) {
	if externalSubject != m.subject {
		return nil, nil
	}
	return m.identities, nil
}

func (m *multiIdentityStore) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (Identity, error) {
	for _, id := range m.identities {
		if id.TenancyUserID == tenancyUserID {
			return id, nil
		}
	}
	return Identity{}, ErrNotFound
}

func (m *multiIdentityStore) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID, organizationID string, profile Profile) (Identity, error) {
	id := Identity{ExternalSubject: externalSubject, TenancyUserID: tenancyUserID, OrganizationID: organizationID, ExternalLogin: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL}
	m.identities = append(m.identities, id)
	return id, nil
}

func (m *multiIdentityStore) UpdateProfile(ctx context.Context, externalSubject string, profile Profile) error {
	m.updates = append(m.updates, profile)
	return nil
}

// multiOrgTenancy embeds fakeTenancy but resolves GetUser/
// ListTenantsForUserInOrg from fixed maps keyed by user id — enough for
// CompleteSelectOrganization to match one of a subject's several
// organization-scoped Identities/Users against the chosen organizationID
// (see Identity's doc on fan-out) without a real Postgres join.
type multiOrgTenancy struct {
	fakeTenancy
	users        map[string]tenancy.User       // userID -> User (carries OrganizationID)
	tenantsInOrg map[string]tenancy.TenantPage // organizationID -> tenants the matched user has membership in
}

func (m *multiOrgTenancy) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	u, ok := m.users[id]
	if !ok {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	return u, nil
}

func (m *multiOrgTenancy) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return m.tenantsInOrg[organizationID], nil
}

// TestCallbackHandler_MultiOrgRedirectsToSelectOrganization confirms a
// returning GitHub subject with Identity rows in more than one
// organization (see Identity's doc) gets redirected to the
// select-organization screen instead of silently signing into one.
// provision()'s multi-identity branch only refreshes display metadata
// (UpdateProfile) — it never touches Tenancy at all — so a plain
// fakeTenancy is enough here.
func TestCallbackHandler_MultiOrgRedirectsToSelectOrganization(t *testing.T) {
	github := newSignupTestGitHub(t)

	store := &multiIdentityStore{
		subject: "42",
		identities: []Identity{
			{ExternalSubject: "42", TenancyUserID: "u1", OrganizationID: "org-1"},
			{ExternalSubject: "42", TenancyUserID: "u2", OrganizationID: "org-2"},
		},
	}
	h := &Handler{
		Store:    store,
		Tenancy:  fakeTenancy{},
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
	if !strings.HasPrefix(loc, "/dashboard/select-organization#token=") {
		t.Fatalf("Location = %q, want the select-organization screen", loc)
	}

	token := tokenFromRedirect(t, rec)
	parsed, err := PeekSelectOrganizationToken(token)
	if err != nil {
		t.Fatalf("PeekSelectOrganizationToken: %v", err)
	}
	if parsed.Subject != "42" {
		t.Fatalf("token = %+v, want Subject=42", parsed)
	}
}

// TestCompleteSelectOrganization confirms it resolves which of the
// subject's several organization-scoped Identities/Users belongs to the
// chosen organization (by checking each candidate's tenancy.User.
// OrganizationID, per CompleteSelectOrganization's doc) and signs into a
// tenant that user actually has membership in there — rejecting an
// organization the client claims but the server can't verify.
func TestCompleteSelectOrganization(t *testing.T) {
	store := &multiIdentityStore{
		subject: "42",
		identities: []Identity{
			{ExternalSubject: "42", TenancyUserID: "u1", OrganizationID: "org-1"},
			{ExternalSubject: "42", TenancyUserID: "u2", OrganizationID: "org-2"},
		},
	}
	tenancyFake := &multiOrgTenancy{
		users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org-1"},
			"u2": {ID: "u2", OrganizationID: "org-2"},
		},
		tenantsInOrg: map[string]tenancy.TenantPage{
			"org-1": {Records: []tenancy.Tenant{{ID: "t1", OrganizationID: "org-1"}}},
		},
	}
	h := &Handler{Store: store, Tenancy: tenancyFake}

	token := SelectOrganizationToken{Subject: "42"}

	userID, tenantID, err := h.CompleteSelectOrganization(context.Background(), token, "org-1")
	if err != nil {
		t.Fatalf("CompleteSelectOrganization: %v", err)
	}
	if userID != "u1" || tenantID != "t1" {
		t.Fatalf("got (%q, %q), want (u1, t1)", userID, tenantID)
	}

	// org-3 has no matching Identity at all for this subject — the
	// client claiming it should fail closed, not sign in somewhere
	// unverified.
	if _, _, err := h.CompleteSelectOrganization(context.Background(), token, "org-3"); err == nil {
		t.Fatal("CompleteSelectOrganization succeeded for an organization the subject has no identity in, want an error")
	}
}

// TestSelectOrganizationToken_SingleUse mirrors
// TestOnboardingToken_SingleUse for the select-organization token.
func TestSelectOrganizationToken_SingleUse(t *testing.T) {
	token := SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42"})
	codes := oauthcode.NewMemory()
	ctx := context.Background()

	if _, err := ParseAndConsumeSelectOrganizationToken(ctx, codes, token); err != nil {
		t.Fatalf("first ParseAndConsumeSelectOrganizationToken: %v", err)
	}
	if _, err := ParseAndConsumeSelectOrganizationToken(ctx, codes, token); !errors.Is(err, ErrTokenUsed) {
		t.Fatalf("second ParseAndConsumeSelectOrganizationToken = %v, want ErrTokenUsed", err)
	}
}
