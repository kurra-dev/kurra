package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/githubauth"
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

func (s *onboardingOrgStore) CreateOrganization(ctx context.Context, name, slug string) (org.Organization, error) {
	s.nextID++
	id := "org-" + string(rune('0'+s.nextID))
	o := org.Organization{ID: id, Name: name, Slug: slug}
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
func (s *onboardingOrgStore) DeleteOrganization(ctx context.Context, id string) error { return nil }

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
}

func newOnboardingTenancyStore() *onboardingTenancyStore {
	return &onboardingTenancyStore{tenants: map[string]tenancy.Tenant{}, users: map[string]tenancy.User{}}
}

func (s *onboardingTenancyStore) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	s.nextTenant++
	id := "tenant-" + string(rune('0'+s.nextTenant))
	t := tenancy.Tenant{ID: id, OrganizationID: organizationID, Name: name, Slug: slug}
	s.tenants[id] = t
	return t, nil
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
func (s *onboardingTenancyStore) ListSwitchableTenants(ctx context.Context, organizationID, email string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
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
func (s *onboardingTenancyStore) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	s.nextUser++
	id := "user-" + string(rune('0'+s.nextUser))
	u := tenancy.User{ID: id, TenantID: tenantID, Email: email}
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
func (s *onboardingTenancyStore) GetUserByEmail(ctx context.Context, tenantID, email string) (tenancy.User, error) {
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
func (s *onboardingTenancyStore) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string) (tenancy.Invite, error) {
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

func newOnboardingTestHandler() (*githubauth.Handler, *onboardingOrgStore, *onboardingTenancyStore, *fakeSwitchSessionStore) {
	orgStore := newOnboardingOrgStore()
	tenancyStore := newOnboardingTenancyStore()
	sessions := newFakeSwitchSessionStore()
	gh := &githubauth.Handler{
		Store:    &fakeGithubIdentityStore{},
		Tenancy:  tenancyStore,
		Org:      orgStore,
		Sessions: sessions,
	}
	return gh, orgStore, tenancyStore, sessions
}

// fakeGithubIdentityStore is a minimal githubauth.Store — the
// onboarding/select-organization endpoints only ever call CreateIdentity
// (fresh signup) or nothing at all (additional-org / select-organization
// paths never touch identity).
type fakeGithubIdentityStore struct {
	created *githubauth.Identity
}

func (s *fakeGithubIdentityStore) GetIdentity(ctx context.Context, externalSubject string) (githubauth.Identity, error) {
	return githubauth.Identity{}, githubauth.ErrNotFound
}
func (s *fakeGithubIdentityStore) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (githubauth.Identity, error) {
	return githubauth.Identity{}, githubauth.ErrNotFound
}
func (s *fakeGithubIdentityStore) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID string, profile githubauth.Profile) (githubauth.Identity, error) {
	id := githubauth.Identity{ExternalSubject: externalSubject, TenancyUserID: tenancyUserID, ExternalLogin: profile.Login}
	s.created = &id
	return id, nil
}
func (s *fakeGithubIdentityStore) UpdateProfile(ctx context.Context, externalSubject string, profile githubauth.Profile) error {
	return nil
}

var _ githubauth.Store = (*fakeGithubIdentityStore)(nil)

func TestGithubOnboardingInfoHandler(t *testing.T) {
	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Login: "octocat", Name: "The Octocat"})

	rec := doJSONRequest(githubOnboardingInfoHandler, http.MethodGet, "/oauth/github/onboarding?token="+token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["login"] != "octocat" || got["has_existing_membership"] != false {
		t.Fatalf("got %+v, want login=octocat has_existing_membership=false", got)
	}

	rec = doJSONRequest(githubOnboardingInfoHandler, http.MethodGet, "/oauth/github/onboarding?token=garbage", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a garbage token", rec.Code)
	}
}

func TestGithubCompleteOnboardingHandler_FreshSignup(t *testing.T) {
	gh, orgStore, tenancyStore, sessions := newOnboardingTestHandler()
	deps := Deps{GitHubAuth: gh}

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

	// The same token can't be redeemed twice.
	rec = doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "Acme Corp", TenantName: "Production"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for a replayed token", rec.Code)
	}
}

func TestGithubCompleteOnboardingHandler_ValidatesNames(t *testing.T) {
	gh, _, _, _ := newOnboardingTestHandler()
	deps := Deps{GitHubAuth: gh}
	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42"})

	rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "  ", TenantName: "Production"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 for a blank org_name", rec.Code)
	}
}

func TestGithubCompleteOnboardingHandler_AdditionalOrg(t *testing.T) {
	gh, orgStore, tenancyStore, _ := newOnboardingTestHandler()
	deps := Deps{GitHubAuth: gh}

	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
		Subject: "42", Login: "octocat", ExistingUserID: "existing-user",
	})

	rec := doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: token, OrgName: "Widget Co", TenantName: "Production"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(orgStore.organizations) != 1 {
		t.Fatalf("organizations created = %d, want 1", len(orgStore.organizations))
	}
	if len(tenancyStore.users) != 0 {
		t.Fatalf("users created = %d, want 0 — an existing identity must not get a second user row", len(tenancyStore.users))
	}
	found := false
	for _, m := range tenancyStore.memberships {
		if m.UserID == "existing-user" && m.Role == tenancy.RoleAdmin {
			found = true
		}
	}
	if !found {
		t.Fatalf("no admin membership recorded for existing-user: %+v", tenancyStore.memberships)
	}
}

func TestGithubSelectOrganizationFlow(t *testing.T) {
	gh, _, tenancyStore, sessions := newOnboardingTestHandler()
	deps := Deps{GitHubAuth: gh, Tenancy: tenancyStore}

	// Seed a user with membership in two organizations' tenants.
	tenancyStore.tenants["t1"] = tenancy.Tenant{ID: "t1", OrganizationID: "org-a", Name: "Acme prod"}
	tenancyStore.tenants["t2"] = tenancy.Tenant{ID: "t2", OrganizationID: "org-b", Name: "Widget prod"}
	tenancyStore.memberships = []tenancy.Membership{
		{UserID: "u1", TenantID: "t1", Role: tenancy.RoleAdmin},
		{UserID: "u1", TenantID: "t2", Role: tenancy.RoleMember},
	}

	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{UserID: "u1", Subject: "42", Login: "octocat"})

	// GET lists both organizations.
	rec := doJSONRequest(githubSelectOrganizationInfoHandler(deps), http.MethodGet, "/oauth/github/select-organization?token="+token, nil)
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

	// POST with an org the user has no membership in fails closed.
	rec = doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
		completeSelectOrganizationBody{Token: token, OrganizationID: "org-c"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an org the user doesn't belong to", rec.Code)
	}

	// POST with a real org signs in — token above wasn't consumed by
	// the failed attempt (ParseAndConsume only succeeds, and consumes,
	// on a valid membership match... actually it consumes on parse
	// regardless — re-sign a fresh token for the success path).
	token = githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{UserID: "u1", Subject: "42", Login: "octocat"})
	rec = doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
		completeSelectOrganizationBody{Token: token, OrganizationID: "org-a"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(sessions.created) != 1 || sessions.created[0].TenantID != "t1" {
		t.Fatalf("sessions created = %+v, want one session into t1", sessions.created)
	}
}

func TestGithubSelectOrganizationNewOrgHandler(t *testing.T) {
	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{
		UserID: "u1", Subject: "42", Login: "octocat", Email: "octocat@example.com",
	})

	rec := doJSONRequest(githubSelectOrganizationNewOrgHandler, http.MethodPost, "/oauth/github/select-organization/new-organization",
		selectOrganizationNewOrgBody{Token: token})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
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
	if onboarding.ExistingUserID != "u1" || onboarding.Subject != "42" {
		t.Fatalf("onboarding token = %+v, want ExistingUserID=u1 Subject=42", onboarding)
	}

	// The select-organization token was consumed — can't be reused.
	if _, err := githubauth.ParseAndConsumeSelectOrganizationToken(token); err == nil {
		t.Fatal("select-organization token was still usable after new-organization consumed it")
	}
}
