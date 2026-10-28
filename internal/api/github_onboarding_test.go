package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// onboardingOrgStore is a minimal, recording org.Store for exercising
// the onboarding/select-organization endpoints — CreateOrganization
// hands back an incrementing id so downstream CreateTenant calls have
// something real to reference.
type onboardingOrgStore struct {
	organizations map[string]org.Organization
	nextID        int
}

func newOnboardingOrgStore() *onboardingOrgStore {
	return &onboardingOrgStore{organizations: map[string]org.Organization{}}
}

func (s *onboardingOrgStore) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	s.nextID++
	id := "org-" + string(rune('0'+s.nextID))
	o := org.Organization{ID: id, Name: name}
	s.organizations[id] = o
	return o, nil
}
func (s *onboardingOrgStore) GetOrganization(ctx context.Context, id string) (org.Organization, error) {
	o, ok := s.organizations[id]
	if !ok {
		return org.Organization{}, org.ErrNotFound
	}
	return o, nil
}
func (s *onboardingOrgStore) SetSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}
func (s *onboardingOrgStore) UpdateOrganization(ctx context.Context, id, name string) (org.Organization, error) {
	return org.Organization{}, nil
}

var _ org.Store = (*onboardingOrgStore)(nil)

// onboardingTenancyStore is a minimal, recording tenancy.Store —
// CreateTenant/CreateUser hand back incrementing ids; AddMembership and
// the membership-scoped list queries are backed by a real in-memory
// membership set, so select-organization's "verify this user actually
// belongs to org X" check has something real to check against.
type onboardingTenancyStore struct {
	tenants     map[string]tenancy.Tenant
	users       map[string]tenancy.User
	memberships []tenancy.Membership
	nextTenant  int
	nextUser    int
	// orgs and owners back ProvisionOrganization: owners maps an
	// organization id to the user made its owner.
	orgs   *onboardingOrgStore
	owners map[string]string
}

func newOnboardingTenancyStore() *onboardingTenancyStore {
	return &onboardingTenancyStore{tenants: map[string]tenancy.Tenant{}, users: map[string]tenancy.User{}, owners: map[string]string{}}
}

func (s *onboardingTenancyStore) ProvisionOrganization(ctx context.Context, p tenancy.NewOrganization) (tenancy.ProvisionedOrganization, error) {
	o, _ := s.orgs.CreateOrganization(ctx, p.Name)
	t, _ := s.CreateTenant(ctx, o.ID, p.TenantName, p.TenantSlug)
	out := tenancy.ProvisionedOrganization{Organization: o, Tenant: t}
	if p.OwnerEmail != "" {
		out.Owner, _ = s.CreateUser(ctx, o.ID, p.OwnerEmail)
		_, _ = s.AddMembership(ctx, out.Owner.ID, t.ID, tenancy.RoleAdmin)
		s.owners[o.ID] = out.Owner.ID
	}
	return out, nil
}

func (s *onboardingTenancyStore) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	s.nextTenant++
	id := "tenant-" + string(rune('0'+s.nextTenant))
	t := tenancy.Tenant{ID: id, OrganizationID: organizationID, Name: name, Slug: slug}
	s.tenants[id] = t
	return t, nil
}
func (s *onboardingTenancyStore) CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, _ tenancy.TenantLimits) (tenancy.Tenant, error) {
	return s.CreateTenant(ctx, organizationID, name, slug)
}
func (s *onboardingTenancyStore) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	t, ok := s.tenants[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, nil
}
func (s *onboardingTenancyStore) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, tenancy.ErrNotFound
}
func (s *onboardingTenancyStore) CountTenants(ctx context.Context) (int, error) {
	return len(s.tenants), nil
}
func (s *onboardingTenancyStore) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	n := 0
	for _, t := range s.tenants {
		if t.OrganizationID == organizationID {
			n++
		}
	}
	return n, nil
}
func (s *onboardingTenancyStore) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}
func (s *onboardingTenancyStore) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}
func (s *onboardingTenancyStore) DeleteTenant(ctx context.Context, id string) error { return nil }
func (s *onboardingTenancyStore) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	seen := map[string]bool{}
	var out []org.Organization
	for _, m := range s.memberships {
		if m.UserID != userID {
			continue
		}
		t := s.tenants[m.TenantID]
		if seen[t.OrganizationID] {
			continue
		}
		seen[t.OrganizationID] = true
		out = append(out, org.Organization{ID: t.OrganizationID})
	}
	return tenancy.OrganizationPage{Records: out}, nil
}
func (s *onboardingTenancyStore) ListOrgMembers(ctx context.Context, organizationID string) ([]tenancy.OrgMember, error) {
	return nil, nil
}
func (s *onboardingTenancyStore) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	var out []tenancy.Tenant
	for _, m := range s.memberships {
		if m.UserID != userID {
			continue
		}
		t, ok := s.tenants[m.TenantID]
		if !ok || t.OrganizationID != organizationID {
			continue
		}
		out = append(out, t)
	}
	return tenancy.TenantPage{Records: out}, nil
}
func (s *onboardingTenancyStore) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	s.nextUser++
	id := "user-" + string(rune('0'+s.nextUser))
	u := tenancy.User{ID: id, OrganizationID: organizationID, Email: email}
	s.users[id] = u
	return u, nil
}
func (s *onboardingTenancyStore) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	u, ok := s.users[id]
	if !ok {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	return u, nil
}
func (s *onboardingTenancyStore) GetUserByEmail(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	return tenancy.User{}, tenancy.ErrNotFound
}
func (s *onboardingTenancyStore) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	return tenancy.UserPage{}, nil
}
func (s *onboardingTenancyStore) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	m := tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}
	s.memberships = append(s.memberships, m)
	return m, nil
}
func (s *onboardingTenancyStore) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	for _, m := range s.memberships {
		if m.UserID == userID && m.TenantID == tenantID {
			return m, nil
		}
	}
	return tenancy.Membership{}, tenancy.ErrNotFound
}
func (s *onboardingTenancyStore) RemoveMembership(ctx context.Context, userID, tenantID string) error {
	for i, m := range s.memberships {
		if m.UserID == userID && m.TenantID == tenantID {
			s.memberships = append(s.memberships[:i], s.memberships[i+1:]...)
			return nil
		}
	}
	return tenancy.ErrNotFound
}
func (s *onboardingTenancyStore) DeleteUser(ctx context.Context, id string) error {
	if _, ok := s.users[id]; !ok {
		return tenancy.ErrNotFound
	}
	delete(s.users, id)
	for i, m := range s.memberships {
		if m.UserID == id {
			s.memberships = append(s.memberships[:i], s.memberships[i+1:]...)
			break
		}
	}
	return nil
}
func (s *onboardingTenancyStore) ListTenantsForOrg(ctx context.Context, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}
func (s *onboardingTenancyStore) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	return tenancy.Invite{}, nil
}
func (s *onboardingTenancyStore) ListInvites(ctx context.Context, tenantID string) ([]tenancy.Invite, error) {
	return nil, nil
}
func (s *onboardingTenancyStore) RevokeInvite(ctx context.Context, tenantID, inviteID string) error {
	return nil
}
func (s *onboardingTenancyStore) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	return tenancy.Invite{}, tenancy.ErrNotFound
}
func (s *onboardingTenancyStore) ConsumeInvite(ctx context.Context, inviteID string) error {
	return tenancy.ErrNotFound
}

var _ tenancy.Store = (*onboardingTenancyStore)(nil)

func doJSONRequest(handler gin.HandlerFunc, method, target string, body any) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var reqBody *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reqBody = bytes.NewReader(b)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, reqBody)
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	handler(c)
	return rec
}

// doTokenLookup GETs target with token in the X-Kurra-Token header, the only
// place the lookup endpoints read it from.
func doTokenLookup(handler gin.HandlerFunc, target, token string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set(onboardingTokenHeader, token)
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	handler(c)
	return rec
}

// onboardingTestDeps is Deps over gh with a process-local single-use store,
// standing in for the shared Postgres one.
func onboardingTestDeps(gh *githubauth.Handler) Deps {
	return Deps{GitHubAuth: gh, OAuthCodes: oauthcode.NewMemory()}
}

func newOnboardingTestHandler() (*githubauth.Handler, *onboardingOrgStore, *onboardingTenancyStore, *fakeSwitchSessionStore, *fakeGithubIdentityStore) {
	orgStore := newOnboardingOrgStore()
	tenancyStore := newOnboardingTenancyStore()
	tenancyStore.orgs = orgStore
	sessions := newFakeSwitchSessionStore()
	identityStore := &fakeGithubIdentityStore{}
	gh := &githubauth.Handler{
		Store:    identityStore,
		Tenancy:  tenancyStore,
		Org:      orgStore,
		Sessions: sessions,
		Config:   githubauth.Config{AllowSignup: true},
	}
	return gh, orgStore, tenancyStore, sessions, identityStore
}

func TestGithubCompleteOnboardingHandler_SignupDisabled(t *testing.T) {
	gh, orgStore, _, _, _ := newOnboardingTestHandler()
	gh.Config.AllowSignup = false
	deps := onboardingTestDeps(gh)

	for name, tok := range map[string]githubauth.OnboardingToken{
		"fresh signup":   {Subject: "42", Email: "person@example.com", Login: "octocat"},
		"additional org": {Subject: "42", Email: "person@example.com", Login: "octocat", IsAdditionalOrganization: true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
				completeOnboardingBody{Token: githubauth.SignOnboardingToken(tok), OrgName: "Acme", TenantName: "Production"})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("a refused onboarding set a cookie")
			}
			if len(orgStore.organizations) != 0 {
				t.Fatalf("organizations = %d, want none created", len(orgStore.organizations))
			}
		})
	}
}

// fakeGithubIdentityStore is a minimal githubauth.Store. A subject can
// now have more than one Identity — one per organization it's ever been
// onboarded/invited into (see githubauth.Identity's doc) — so this keeps
// a slice rather than a single value.
type fakeGithubIdentityStore struct {
	identities []githubauth.Identity
}

func (s *fakeGithubIdentityStore) ListIdentitiesBySubject(ctx context.Context, externalSubject string) ([]githubauth.Identity, error) {
	var out []githubauth.Identity
	for _, id := range s.identities {
		if id.ExternalSubject == externalSubject {
			out = append(out, id)
		}
	}
	return out, nil
}
func (s *fakeGithubIdentityStore) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (githubauth.Identity, error) {
	for _, id := range s.identities {
		if id.TenancyUserID == tenancyUserID {
			return id, nil
		}
	}
	return githubauth.Identity{}, githubauth.ErrNotFound
}
func (s *fakeGithubIdentityStore) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID, organizationID string, profile githubauth.Profile) (githubauth.Identity, error) {
	id := githubauth.Identity{ExternalSubject: externalSubject, TenancyUserID: tenancyUserID, OrganizationID: organizationID, ExternalLogin: profile.Login}
	s.identities = append(s.identities, id)
	return id, nil
}
func (s *fakeGithubIdentityStore) UpdateProfile(ctx context.Context, externalSubject string, profile githubauth.Profile) error {
	return nil
}

var _ githubauth.Store = (*fakeGithubIdentityStore)(nil)

func TestGithubOnboardingInfoHandler(t *testing.T) {
	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Login: "octocat", Name: "The Octocat"})

	gh, _, _, _, _ := newOnboardingTestHandler()
	infoHandler := githubOnboardingInfoHandler(Deps{GitHubAuth: gh})

	// The query form is not accepted: a token never travels in a URL.
	rec := doJSONRequest(infoHandler, http.MethodGet, "/oauth/github/onboarding?token="+token, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("query-form status = %d, want 400", rec.Code)
	}

	rec = doTokenLookup(infoHandler, "/oauth/github/onboarding", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["login"] != "octocat" || got["has_existing_membership"] != false || got["can_create_organization"] != true {
		t.Fatalf("got %+v, want login=octocat has_existing_membership=false can_create_organization=true", got)
	}

	gh.Config.AllowSignup = false
	rec = doTokenLookup(infoHandler, "/oauth/github/onboarding", token)
	got = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["can_create_organization"] != false {
		t.Fatalf("got %+v, want can_create_organization=false without self-signup", got)
	}

	rec = doTokenLookup(infoHandler, "/oauth/github/onboarding", "garbage")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a garbage token", rec.Code)
	}
}

func TestGithubCompleteOnboardingHandler_FreshSignup(t *testing.T) {
	gh, orgStore, tenancyStore, sessions, _ := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)

	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat"})

	rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "Acme Corp", TenantName: "Production"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Set-Cookie") == "" {
		t.Fatal("no session cookie set")
	}
	if len(sessions.created) != 1 {
		t.Fatalf("sessions created = %d, want 1", len(sessions.created))
	}
	if len(orgStore.organizations) != 1 {
		t.Fatalf("organizations created = %d, want 1", len(orgStore.organizations))
	}
	if len(tenancyStore.users) != 1 {
		t.Fatalf("users created = %d, want 1", len(tenancyStore.users))
	}
	for orgID := range orgStore.organizations {
		if _, ok := tenancyStore.users[tenancyStore.owners[orgID]]; !ok {
			t.Fatalf("organization %s has no owner (owners %v)", orgID, tenancyStore.owners)
		}
	}

	// The same token can't be redeemed twice.
	rec = doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "Acme Corp", TenantName: "Production"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for a replayed token", rec.Code)
	}
}

func TestGithubCompleteOnboardingHandler_ValidatesNames(t *testing.T) {
	gh, _, _, _, _ := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)
	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42"})

	rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "  ", TenantName: "Production"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for a blank org_name", rec.Code)
	}
}

// TestGithubCompleteOnboardingHandler_AdditionalOrg confirms the
// "+ Create a new organization" path (IsAdditionalOrganization set):
// CompleteOnboarding ALWAYS creates a brand-new, organization-scoped
// User even here — a User is never shared across organizations (see
// tenancy.User's doc) — this is the actual bug this redesign fixed (the
// old behavior reused the same user_id across organizations).
func TestGithubCompleteOnboardingHandler_AdditionalOrg(t *testing.T) {
	gh, orgStore, tenancyStore, _, _ := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)

	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
		Subject: "42", Email: "person@example.com", Login: "octocat", IsAdditionalOrganization: true,
	})

	rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "Widget Co", TenantName: "Production"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(orgStore.organizations) != 1 {
		t.Fatalf("organizations created = %d, want 1", len(orgStore.organizations))
	}
	if len(tenancyStore.users) != 1 {
		t.Fatalf("users created = %d, want 1 — a brand-new User row, never a reused one", len(tenancyStore.users))
	}
	var newUserID string
	for id := range tenancyStore.users {
		newUserID = id
	}
	found := false
	for _, m := range tenancyStore.memberships {
		if m.UserID == newUserID && m.Role == tenancy.RoleAdmin {
			found = true
		}
	}
	if !found {
		t.Fatalf("no admin membership recorded for the new user %q: %+v", newUserID, tenancyStore.memberships)
	}
}

// TestGithubSelectOrganizationFlow confirms the select-organization
// screen enumerates every organization a GitHub subject has an Identity
// in, and that completing it re-verifies membership server-side rather
// than trusting the client's chosen organization_id. Under the
// org-scoped User redesign (see tenancy.User's doc), the subject fans
// out into TWO distinct Identities/Users here — one per organization —
// not one shared user_id switching contexts.
func TestGithubSelectOrganizationFlow(t *testing.T) {
	gh, orgStore, tenancyStore, sessions, identityStore := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)
	deps.Tenancy, deps.Org = tenancyStore, orgStore

	orgStore.organizations["org-a"] = org.Organization{ID: "org-a", Name: "Acme"}
	orgStore.organizations["org-b"] = org.Organization{ID: "org-b", Name: "Widget Co"}
	tenancyStore.tenants["t1"] = tenancy.Tenant{ID: "t1", OrganizationID: "org-a", Name: "Acme prod"}
	tenancyStore.tenants["t2"] = tenancy.Tenant{ID: "t2", OrganizationID: "org-b", Name: "Widget prod"}
	tenancyStore.users["u-a"] = tenancy.User{ID: "u-a", OrganizationID: "org-a", Email: "octocat@example.com"}
	tenancyStore.users["u-b"] = tenancy.User{ID: "u-b", OrganizationID: "org-b", Email: "octocat@example.com"}
	tenancyStore.memberships = []tenancy.Membership{
		{UserID: "u-a", TenantID: "t1", Role: tenancy.RoleAdmin},
		{UserID: "u-b", TenantID: "t2", Role: tenancy.RolePublisher},
	}
	identityStore.identities = []githubauth.Identity{
		{ExternalSubject: "42", TenancyUserID: "u-a", OrganizationID: "org-a"},
		{ExternalSubject: "42", TenancyUserID: "u-b", OrganizationID: "org-b"},
	}

	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{Subject: "42", Login: "octocat"})

	// GET lists both organizations.
	rec := doJSONRequest(githubSelectOrganizationInfoHandler(deps), http.MethodGet, "/oauth/github/select-organization?token="+token, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("query-form status = %d, want 400", rec.Code)
	}
	rec = doTokenLookup(githubSelectOrganizationInfoHandler(deps), "/oauth/github/select-organization", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var info struct {
		Organizations []organizationChoice `json:"organizations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(info.Organizations) != 2 {
		t.Fatalf("organizations = %+v, want 2", info.Organizations)
	}

	// POST with an org the subject has no Identity in fails closed.
	rec = doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
		completeSelectOrganizationBody{Token: token, OrganizationID: "org-c"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an org the user doesn't belong to", rec.Code)
	}

	// POST with a real org signs in — re-sign a fresh token since the
	// failed attempt above already consumed the first one (ParseAndConsume
	// marks a token used on parse, regardless of what happens after).
	token = githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{Subject: "42", Login: "octocat"})
	rec = doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
		completeSelectOrganizationBody{Token: token, OrganizationID: "org-a"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(sessions.created) != 1 || sessions.created[0].TenantID != "t1" {
		t.Fatalf("sessions created = %+v, want one session into t1", sessions.created)
	}
	if sessions.created[0].UserID != "u-a" {
		t.Fatalf("sessions created = %+v, want the org-a-scoped user u-a, not a shared cross-org id", sessions.created)
	}
}

func TestGithubSelectOrganizationNewOrgHandler(t *testing.T) {
	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{
		Subject: "42", Login: "octocat", Email: "octocat@example.com",
	})
	deps := Deps{OAuthCodes: oauthcode.NewMemory()}

	rec := doJSONRequest(githubSelectOrganizationNewOrgHandler(deps), http.MethodPost, "/oauth/github/select-organization/new-organization",
		selectOrganizationNewOrgBody{Token: token})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store on a response carrying a token", cc)
	}
	var got struct {
		OnboardingToken string `json:"onboarding_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	onboarding, err := githubauth.PeekOnboardingToken(got.OnboardingToken)
	if err != nil {
		t.Fatalf("PeekOnboardingToken: %v", err)
	}
	if !onboarding.IsAdditionalOrganization || onboarding.Subject != "42" {
		t.Fatalf("onboarding token = %+v, want IsAdditionalOrganization=true Subject=42", onboarding)
	}

	// The select-organization token was consumed — can't be reused.
	if _, err := githubauth.ParseAndConsumeSelectOrganizationToken(context.Background(), deps.OAuthCodes, token); !errors.Is(err, githubauth.ErrTokenUsed) {
		t.Fatalf("select-organization token reuse = %v, want ErrTokenUsed after new-organization consumed it", err)
	}
}

func TestGithubOnboardingHandlers_RefuseAnOversizedBody(t *testing.T) {
	gh, orgStore, _, _, _ := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)
	big := strings.Repeat("a", DefaultJSONBodyLimit)
	for name, handler := range map[string]gin.HandlerFunc{
		"accept invite":       githubAcceptInviteHandler(deps),
		"complete onboarding": githubCompleteOnboardingHandler(deps),
		"complete select org": githubCompleteSelectOrganizationHandler(deps),
		"select org new org":  githubSelectOrganizationNewOrgHandler(deps),
	} {
		t.Run(name, func(t *testing.T) {
			rec := doJSONRequest(handler, http.MethodPost, "/x", map[string]string{"token": big})
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413 (body: %.200s)", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Set-Cookie") != "" || len(orgStore.organizations) != 0 {
				t.Fatalf("a refused body signed in or created an organization")
			}
		})
	}
}

// failingOAuthCodes is a single-use store that is down.
type failingOAuthCodes struct{}

func (failingOAuthCodes) Consume(context.Context, string, time.Time) (bool, error) {
	return false, errors.New("store down")
}

// A token redeems once across replicas: a second Deps sharing the store (the
// database in production) refuses a token the first already spent, on every
// endpoint that spends one.
func TestGithubOnboardingTokens_RedeemOnceAcrossReplicas(t *testing.T) {
	shared := oauthcode.NewMemory()
	replica := func() (Deps, *onboardingTenancyStore, *onboardingOrgStore, *githubauth.Handler) {
		gh, orgStore, tenancyStore, _, identityStore := newOnboardingTestHandler()
		orgStore.organizations["org-a"] = org.Organization{ID: "org-a", Name: "Acme"}
		tenancyStore.tenants["t1"] = tenancy.Tenant{ID: "t1", OrganizationID: "org-a"}
		tenancyStore.users["u-a"] = tenancy.User{ID: "u-a", OrganizationID: "org-a", Email: "o@example.com"}
		tenancyStore.memberships = []tenancy.Membership{{UserID: "u-a", TenantID: "t1", Role: tenancy.RoleAdmin}}
		identityStore.identities = []githubauth.Identity{{ExternalSubject: "42", TenancyUserID: "u-a", OrganizationID: "org-a"}}
		return Deps{GitHubAuth: gh, Tenancy: tenancyStore, Org: orgStore, OAuthCodes: shared}, tenancyStore, orgStore, gh
	}
	a, _, _, _ := replica()
	b, _, _, _ := replica()

	sel := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{Subject: "42", Login: "octocat"})
	body := completeSelectOrganizationBody{Token: sel, OrganizationID: "org-a"}
	if rec := doJSONRequest(githubCompleteSelectOrganizationHandler(a), http.MethodPost, "/oauth/github/select-organization", body); rec.Code != http.StatusOK {
		t.Fatalf("select-organization on replica A = %d (body: %s)", rec.Code, rec.Body.String())
	}
	rec := doJSONRequest(githubCompleteSelectOrganizationHandler(b), http.MethodPost, "/oauth/github/select-organization", body)
	if rec.Code != http.StatusUnprocessableEntity || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("select-organization replay on replica B = %d, cookie %q; want 422 and no session", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	if rec := doJSONRequest(githubSelectOrganizationNewOrgHandler(b), http.MethodPost, "/oauth/github/select-organization/new-organization",
		selectOrganizationNewOrgBody{Token: sel}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("new-organization replay on replica B = %d, want 422", rec.Code)
	}

	onb := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "o@example.com", Login: "octocat"})
	create := completeOnboardingBody{Token: onb, OrgName: "Acme", TenantName: "Prod"}
	if rec := doJSONRequest(githubCompleteOnboardingHandler(a), http.MethodPost, "/oauth/github/onboarding", create); rec.Code != http.StatusOK {
		t.Fatalf("onboarding on replica A = %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := doJSONRequest(githubCompleteOnboardingHandler(b), http.MethodPost, "/oauth/github/onboarding", create); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("onboarding replay on replica B = %d, want 422", rec.Code)
	}
}

// A single-use store that is missing or down refuses every spend of a token
// with a 500 and no session, never a silent allow.
func TestGithubOnboardingTokens_FailClosedWithoutStore(t *testing.T) {
	sel := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{Subject: "42"})
	onb := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "o@example.com"})

	for name, codes := range map[string]oauthcode.Store{"nil": nil, "failing": failingOAuthCodes{}} {
		t.Run(name, func(t *testing.T) {
			gh, _, _, sessions, _ := newOnboardingTestHandler()
			deps := Deps{GitHubAuth: gh, OAuthCodes: codes}

			for what, rec := range map[string]*httptest.ResponseRecorder{
				"select-organization": doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
					completeSelectOrganizationBody{Token: sel, OrganizationID: "org-a"}),
				"new-organization": doJSONRequest(githubSelectOrganizationNewOrgHandler(deps), http.MethodPost, "/oauth/github/select-organization/new-organization",
					selectOrganizationNewOrgBody{Token: sel}),
				"onboarding": doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
					completeOnboardingBody{Token: onb, OrgName: "Acme", TenantName: "Prod"}),
				"accept-invite": doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
					acceptInviteBody{Token: onb, InviteID: "inv-1"}),
			} {
				// accept-invite checks the invite first, so a store fault there
				// shows as the missing invite; it never reaches a session.
				if what != "accept-invite" && rec.Code != http.StatusInternalServerError {
					t.Errorf("%s with a %s store = %d, want 500", what, name, rec.Code)
				}
				if rec.Header().Get("Set-Cookie") != "" {
					t.Errorf("%s with a %s store set a session cookie", what, name)
				}
			}
			if len(sessions.created) != 0 {
				t.Errorf("sessions created = %d, want none", len(sessions.created))
			}
		})
	}
}
