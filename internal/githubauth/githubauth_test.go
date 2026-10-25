package githubauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// recordingAuditStore is a minimal audit.Store that only needs to
// capture what Record was called with.
type recordingAuditStore struct {
	events []audit.Event
}

func (r *recordingAuditStore) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}
func (r *recordingAuditStore) ListForTenant(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListDistinctActions(context.Context, string, audit.Filter) ([]string, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListForOrganization(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListForOrgTenants(context.Context, string, []string, bool, audit.Filter) (audit.Page, error) {
	panic("not used")
}
func (r *recordingAuditStore) ListDistinctActionsForOrgTenants(context.Context, string, []string, bool, audit.Filter) ([]string, error) {
	panic("not used")
}

func newRecordingAudit() (*audit.Logger, *recordingAuditStore) {
	store := &recordingAuditStore{}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	return audit.NewLogger(discard, store), store
}

func TestIsSafeRedirectPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/oauth/terraform/authz?state=xyz", true},
		{"/dashboard/", true},
		{"", false},
		{"relative/path", false},                        // no leading slash
		{"//evil.example.com/phish", false},             // protocol-relative
		{"https://evil.example.com/phish", false},       // absolute, wrong scheme
		{"/ok\\..\\evil.example.com", false},            // backslash trick
		{"/redirect?to=https://evil.example.com", true}, // scheme lives in the query, not the path — still same-origin
	}
	for _, tc := range cases {
		if got := isSafeRedirectPath(tc.path); got != tc.want {
			t.Errorf("isSafeRedirectPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestLoginHandler_SetsNextCookieOnlyWhenSafe(t *testing.T) {
	h := &Handler{Config: Config{ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1"}}

	t.Run("safe next", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/github/login?next="+url.QueryEscape("/oauth/terraform/authz?state=xyz"), nil)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		h.LoginHandler()(c)

		if got := findCookie(rec, oauthNextCookie); got != "/oauth/terraform/authz?state=xyz" {
			t.Errorf("next cookie = %q, want the safe path preserved", got)
		}
	})

	t.Run("unsafe next is dropped, not stored", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/github/login?next="+url.QueryEscape("https://evil.example.com/phish"), nil)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		h.LoginHandler()(c)

		if got := findCookie(rec, oauthNextCookie); got != "" {
			t.Errorf("next cookie = %q, want no cookie set for an unsafe next", got)
		}
	})
}

// The login-flow cookies are Secure whenever kurra's base URL is HTTPS, as it
// is behind a proxy that ends TLS, and stay usable on a plain-HTTP dev setup.
func TestLoginHandler_CookiesAreSecureOnAnHTTPSBaseURL(t *testing.T) {
	for base, want := range map[string]bool{"https://kurra.example.com": true, "http://localhost:8080": false, "": false} {
		h := &Handler{Config: Config{ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1", BaseURL: base}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/oauth/github/login?next="+url.QueryEscape("/dashboard/"), nil)
		h.LoginHandler()(c)

		seen := 0
		for _, ck := range rec.Result().Cookies() {
			if ck.Name != oauthStateCookie && ck.Name != oauthNextCookie {
				continue
			}
			seen++
			if ck.Secure != want || !ck.HttpOnly {
				t.Errorf("base %q: cookie %s Secure=%v HttpOnly=%v, want Secure=%v HttpOnly=true", base, ck.Name, ck.Secure, ck.HttpOnly, want)
			}
		}
		if seen != 2 {
			t.Errorf("base %q: saw %d login cookies, want 2", base, seen)
		}
	}
}

// findCookie returns name's cookie value, unescaped the same way gin's
// own Context.Cookie does on read (SetCookie url.QueryEscapes the value
// going out).
func findCookie(rec *httptest.ResponseRecorder, name string) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			v, _ := url.QueryUnescape(c.Value)
			return v
		}
	}
	return ""
}

// fakeStore is a minimal githubauth.Store — first login always misses,
// so CallbackHandler exercises the provisioning path every time.
type fakeStore struct{}

func (fakeStore) ListIdentitiesBySubject(ctx context.Context, externalSubject string) ([]Identity, error) {
	return nil, nil
}
func (fakeStore) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (Identity, error) {
	return Identity{}, ErrNotFound
}
func (fakeStore) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID, organizationID string, profile Profile) (Identity, error) {
	return Identity{ExternalSubject: externalSubject, TenancyUserID: tenancyUserID, OrganizationID: organizationID, ExternalLogin: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL}, nil
}
func (fakeStore) UpdateProfile(ctx context.Context, externalSubject string, profile Profile) error {
	return nil
}

// fakeTenancy is a minimal tenancy.Store — enough for provision() to
// create a user/membership. GetTenant errors so signIn's effective-
// settings lookup falls back to Config's defaults (the same tolerated
// failure path its own doc describes), without this fake needing to
// fake a real org.Store round trip too.
//
// invite, when set, is what FindPendingInviteByLogin matches — zero
// value (nil) means "no pending invite," the default every existing
// test case relies on.
type fakeTenancy struct {
	invite *tenancy.Invite
}

func (fakeTenancy) CreateTenant(ctx context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}

func (fakeTenancy) CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, _ tenancy.TenantLimits) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}

// GetTenant succeeds with a fixed organization ("org1") — provision()
// needs this to resolve a tenant's OrganizationID before it can call the
// now-organization-scoped CreateUser/GetUserByEmail (see tenancy.User's
// doc). signIn's later effective-settings lookup still ends up failing
// and falling back to Config's defaults, just one step further along at
// fakeOrg.GetOrganization instead of here.
func (fakeTenancy) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: id, OrganizationID: "org1"}, nil
}
func (fakeTenancy) GetTenantBySlug(ctx context.Context, slug string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, errors.New("not found")
}
func (fakeTenancy) CountTenants(ctx context.Context) (int, error) { return 0, nil }
func (fakeTenancy) CountTenantsForOrg(ctx context.Context, organizationID string) (int, error) {
	return 0, nil
}
func (fakeTenancy) SetTenantSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}
func (fakeTenancy) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	return tenancy.User{ID: "u1", OrganizationID: organizationID, Email: email}, nil
}
func (fakeTenancy) GetUser(ctx context.Context, id string) (tenancy.User, error) {
	return tenancy.User{ID: id}, nil
}
func (fakeTenancy) ListUsers(ctx context.Context, tenantID string, filter tenancy.UserListFilter) (tenancy.UserPage, error) {
	return tenancy.UserPage{}, nil
}
func (fakeTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}
func (fakeTenancy) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	return tenancy.Membership{}, nil
}
func (fakeTenancy) RemoveMembership(ctx context.Context, userID, tenantID string) error { return nil }
func (fakeTenancy) DeleteUser(ctx context.Context, id string) error                     { return nil }
func (fakeTenancy) UpdateTenant(ctx context.Context, id, name string) (tenancy.Tenant, error) {
	return tenancy.Tenant{}, nil
}
func (fakeTenancy) DeleteTenant(ctx context.Context, id string) error { return nil }
func (fakeTenancy) ListOrganizationsForUser(ctx context.Context, userID string, filter tenancy.OrganizationListFilter) (tenancy.OrganizationPage, error) {
	return tenancy.OrganizationPage{}, nil
}

// ListTenantsForUserInOrg returns one fixed tenant — enough for
// provision()'s "existing user, single organization" path (case 1 in its
// switch on len(identities)) to find somewhere real to sign into.
func (fakeTenancy) ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{Records: []tenancy.Tenant{{ID: "t1", OrganizationID: organizationID}}}, nil
}
func (fakeTenancy) ListOrgMembers(ctx context.Context, organizationID string) ([]tenancy.OrgMember, error) {
	return nil, nil
}
func (fakeTenancy) ListTenantsForOrg(ctx context.Context, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	return tenancy.TenantPage{}, nil
}
func (fakeTenancy) GetUserByEmail(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	return tenancy.User{}, tenancy.ErrNotFound
}
func (fakeTenancy) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	return tenancy.Invite{}, nil
}
func (fakeTenancy) ListInvites(ctx context.Context, tenantID string) ([]tenancy.Invite, error) {
	return nil, nil
}
func (fakeTenancy) RevokeInvite(ctx context.Context, tenantID, inviteID string) error { return nil }
func (fakeTenancy) ConsumeInvite(ctx context.Context, inviteID string) error          { return nil }

// FindPendingInviteByLogin matches f.invite case-insensitively when set
// — see fakeTenancy's doc.
func (f fakeTenancy) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	if f.invite != nil && strings.EqualFold(f.invite.GitHubLogin, githubLogin) {
		return *f.invite, nil
	}
	return tenancy.Invite{}, tenancy.ErrNotFound
}

var _ org.Store = fakeOrg{}

type fakeOrg struct{}

func (fakeOrg) CreateOrganization(ctx context.Context, name string) (org.Organization, error) {
	return org.Organization{}, nil
}
func (fakeOrg) GetOrganization(ctx context.Context, id string) (org.Organization, error) {
	return org.Organization{}, errors.New("not found")
}
func (fakeOrg) SetSettings(ctx context.Context, id string, settings map[string]any) error {
	return nil
}
func (fakeOrg) UpdateOrganization(ctx context.Context, id, name string) (org.Organization, error) {
	return org.Organization{}, nil
}

// fakeSessions is a minimal session.Store — Create just needs to
// succeed so signIn reaches its final redirect.
type fakeSessions struct{}

func (fakeSessions) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, session.Session, error) {
	return "cgs_test", session.Session{ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (fakeSessions) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	return auth.Principal{}, session.ErrInvalidSession
}
func (fakeSessions) Revoke(ctx context.Context, plaintext string) error        { return nil }
func (fakeSessions) RevokeAllForUser(ctx context.Context, userID string) error { return nil }
func (fakeSessions) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	return nil
}
func (fakeSessions) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	return nil, nil
}
func (fakeSessions) RevokeByID(ctx context.Context, id string) error { return nil }
func (fakeSessions) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	return nil
}
func (fakeSessions) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// TestCallbackHandler_RedirectsToNextAfterSignIn is the end-to-end check
// for this package's half of the terraform-login bridge: a next cookie
// set by LoginHandler survives the round trip through a faked GitHub and
// comes back out as CallbackHandler's final redirect, instead of the
// default dashboard path.
func TestCallbackHandler_RedirectsToNextAfterSignIn(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture, not a real credential
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := &Handler{
		Store:    fakeStore{},
		Tenancy:  fakeTenancy{},
		Org:      fakeOrg{},
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1", Join: JoinPolicy{Any: true},
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	// Prime the request with exactly the state + next cookies
	// LoginHandler would have set.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	// Secure/HttpOnly/SameSite are response-cookie attributes; AddCookie
	// sends only Name=Value on an outgoing request, so they're irrelevant
	// here (gosec's G124 doesn't know that).
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"})                       //nolint:gosec
	req.AddCookie(&http.Cookie{Name: oauthNextCookie, Value: "/oauth/terraform/authz?state=xyz"}) //nolint:gosec

	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if loc != "/oauth/terraform/authz?state=xyz" {
		t.Fatalf("redirect = %q, want the preserved next path", loc)
	}
}

// TestCallbackHandler_InvalidStateRecordsAuthFailure covers the CSRF-
// suspicious case (missing/mismatched oauth state) — a rejected access
// attempt PCI-DSS 10.2.4 wants captured, with no identity known yet.
func TestCallbackHandler_InvalidStateRecordsAuthFailure(t *testing.T) {
	auditLogger, auditStore := newRecordingAudit()
	h := &Handler{
		Store: fakeStore{}, Tenancy: fakeTenancy{}, Org: fakeOrg{}, Sessions: fakeSessions{},
		Audit:  auditLogger,
		Config: Config{ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1"},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "a-different-state"}) //nolint:gosec

	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionAuthFailure {
		t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionAuthFailure)
	}
}

// TestCallbackHandler_CodeExchangeFailureRecordsAuthFailure covers
// GitHub itself refusing the code exchange (expired/already-used/invalid
// code) — same PCI-DSS 10.2.4 coverage as the invalid-state case above.
func TestCallbackHandler_CodeExchangeFailureRecordsAuthFailure(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubTokenResponse{Error: "bad_verification_code", ErrorDescription: "expired"})
	}))
	defer github.Close()

	auditLogger, auditStore := newRecordingAudit()
	h := &Handler{
		Store: fakeStore{}, Tenancy: fakeTenancy{}, Org: fakeOrg{}, Sessions: fakeSessions{},
		Audit:  auditLogger,
		Config: Config{ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1"},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec

	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionAuthFailure {
		t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionAuthFailure)
	}
}

// erroringTenancy embeds fakeTenancy but fails CreateUser the way a real
// tenancy.Store does on a bad tenant id — e.g. the
// "users_tenant_id_fkey" foreign-key violation Postgres raises for an
// unprovisioned tenant — to drive TestCallbackHandler_ProvisioningFailureHidesRawError's
// 500 path.
type erroringTenancy struct{ fakeTenancy }

func (erroringTenancy) CreateUser(ctx context.Context, tenantID, email string) (tenancy.User, error) {
	return tenancy.User{}, errors.New(`insert or update on table "users" violates foreign key constraint "users_tenant_id_fkey" (SQLSTATE=23503)`)
}

// TestCallbackHandler_ProvisioningFailureHidesRawError checks that a
// provisioning failure — a DB error, in production a raw SQLSTATE-bearing
// message — never reaches the browser: the response is the fixed generic
// error page, not err.Error(). See writeInternalErrorPage.
func TestCallbackHandler_ProvisioningFailureHidesRawError(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture, not a real credential
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := &Handler{
		Store:    fakeStore{},
		Tenancy:  erroringTenancy{},
		Org:      fakeOrg{},
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1", Join: JoinPolicy{Any: true},
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec

	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "SQLSTATE") || strings.Contains(body, "users_tenant_id_fkey") {
		t.Fatalf("response body leaked the raw provisioning error: %s", body)
	}
	if !strings.Contains(body, "Something went wrong") {
		t.Fatalf("response body = %q, want the generic branded error page", body)
	}
}

// profileStore is a stateful githubauth.Store — unlike fakeStore, it
// actually remembers the identity it creates, so a second CallbackHandler
// call in the same test hits the GetIdentity-succeeds branch of
// provision() and exercises UpdateProfile.
type profileStore struct {
	identity *Identity
	updates  []Profile
}

func (s *profileStore) ListIdentitiesBySubject(ctx context.Context, externalSubject string) ([]Identity, error) {
	if s.identity == nil || s.identity.ExternalSubject != externalSubject {
		return nil, nil
	}
	return []Identity{*s.identity}, nil
}
func (s *profileStore) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (Identity, error) {
	if s.identity == nil || s.identity.TenancyUserID != tenancyUserID {
		return Identity{}, ErrNotFound
	}
	return *s.identity, nil
}

func (s *profileStore) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID, organizationID string, profile Profile) (Identity, error) {
	id := Identity{ExternalSubject: externalSubject, TenancyUserID: tenancyUserID, OrganizationID: organizationID, ExternalLogin: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL}
	s.identity = &id
	return id, nil
}

func (s *profileStore) UpdateProfile(ctx context.Context, externalSubject string, profile Profile) error {
	s.updates = append(s.updates, profile)
	s.identity.ExternalLogin, s.identity.Name, s.identity.AvatarURL = profile.Login, profile.Name, profile.AvatarURL
	return nil
}

// TestCallbackHandler_CapturesAndRefreshesProfile checks that a first
// login captures GitHub's login/name/avatar_url onto a new Identity, and
// that a later login from the same account — even one whose GitHub
// handle has since been renamed — refreshes the existing row via
// UpdateProfile rather than leaving it stale.
func TestCallbackHandler_CapturesAndRefreshesProfile(t *testing.T) {
	login := "octocat"
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture, not a real credential
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Login: login, Name: "The Octocat", AvatarURL: "https://example.com/a.png", Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	store := &profileStore{}
	h := &Handler{
		Store:    store,
		Tenancy:  fakeTenancy{},
		Org:      fakeOrg{},
		Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1", Join: JoinPolicy{Any: true},
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	login2 := func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
		req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		h.CallbackHandler()(c)
		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
	}

	login2()
	if store.identity == nil || store.identity.ExternalLogin != "octocat" {
		t.Fatalf("first login: identity = %+v, want login %q captured on create", store.identity, "octocat")
	}
	if len(store.updates) != 0 {
		t.Fatalf("first login: UpdateProfile called %d times, want 0 — first login creates, it doesn't update", len(store.updates))
	}

	login = "octocat-renamed" // simulate a GitHub handle rename between logins
	login2()
	if len(store.updates) != 1 || store.updates[0].Login != "octocat-renamed" {
		t.Fatalf("second login: updates = %+v, want one update carrying the renamed login", store.updates)
	}
	if store.identity.ExternalLogin != "octocat-renamed" {
		t.Fatalf("second login: identity.ExternalLogin = %q, want refreshed to %q", store.identity.ExternalLogin, "octocat-renamed")
	}
}

// invitedTenancy embeds fakeTenancy (so FindPendingInviteByLogin still
// resolves from its invite field) but records AddMembership's role and
// ConsumeInvite's argument — TestCallbackHandler_ProvisionsFromInvite's
// way of confirming provisionFromInvite used the invite's role, not
// Config.DefaultRole, and actually marked the invite accepted.
type invitedTenancy struct {
	fakeTenancy
	gotRole    tenancy.Role
	consumedID string
}

func (t *invitedTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	t.gotRole = role
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}
func (t *invitedTenancy) ConsumeInvite(ctx context.Context, inviteID string) error {
	t.consumedID = inviteID
	return nil
}

// capturingSessions embeds fakeSessions but records the tenantID Create
// was called with — TestCallbackHandler_ProvisionsFromInvite's way of
// confirming the browser session actually lands in the invited tenant,
// not Config.DefaultTenantID.
type capturingSessions struct {
	fakeSessions
	gotTenantID string
}

func (s *capturingSessions) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, session.Session, error) {
	s.gotTenantID = tenantID
	return "cgs_test", session.Session{ExpiresAt: time.Now().Add(time.Hour)}, nil
}

// TestCallbackHandler_PendingInviteDoesNotAutoProvision confirms a
// brand-new GitHub login matching a pending invite is NOT silently placed
// in the invite's tenant: it goes to onboarding, and the invite stays
// unconsumed until AcceptInvite.
func TestCallbackHandler_PendingInviteDoesNotAutoProvision(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture, not a real credential
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Login: "octocat", Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	tenancyStore := &invitedTenancy{fakeTenancy: fakeTenancy{invite: &tenancy.Invite{
		ID: "invite-1", TenantID: "invited-tenant", GitHubLogin: "octocat", GitHubUserID: "42", Role: tenancy.RoleSecurityManager,
	}}}
	sessions := &capturingSessions{}
	h := &Handler{
		Store:    fakeStore{},
		Tenancy:  tenancyStore,
		Org:      fakeOrg{},
		Sessions: sessions,
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", AllowSignup: true,
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	h.httpClient = githubTestClient(github.URL)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?code=abc&state=the-state", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Result().Header.Get("Location"); !strings.HasPrefix(loc, "/dashboard/onboarding#token=") { //nolint:bodyclose
		t.Fatalf("Location = %q, want the onboarding screen", loc)
	}
	if sessions.gotTenantID != "" {
		t.Fatalf("a session was created for tenant %q, want none before acceptance", sessions.gotTenantID)
	}
	if tenancyStore.gotRole != "" || tenancyStore.consumedID != "" {
		t.Fatalf("invite was acted on without acceptance: role=%q consumed=%q", tenancyStore.gotRole, tenancyStore.consumedID)
	}
}

// TestAcceptInvite confirms explicit acceptance joins the invite's
// tenant with its role and consumes it, matching the login
// case-insensitively, and refuses a mismatched invite id or a token
// without a verified email.
func TestAcceptInvite(t *testing.T) {
	newHandler := func() (*Handler, *invitedTenancy) {
		ts := &invitedTenancy{fakeTenancy: fakeTenancy{invite: &tenancy.Invite{
			ID: "invite-1", TenantID: "invited-tenant", GitHubLogin: "octocat", GitHubUserID: "42", Role: tenancy.RoleSecurityManager,
		}}}
		return &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}}, ts
	}
	tok := OnboardingToken{Subject: "42", Email: "person@example.com", Login: "OctoCat"}

	h, ts := newHandler()
	if _, _, ok := h.PendingInvite(context.Background(), tok); !ok {
		t.Fatal("PendingInvite: want the invite offered (case-insensitive login match)")
	}
	_, tenantID, err := h.AcceptInvite(context.Background(), tok, "invite-1")
	if err != nil {
		t.Fatalf("AcceptInvite: %v", err)
	}
	if tenantID != "invited-tenant" || ts.gotRole != tenancy.RoleSecurityManager || ts.consumedID != "invite-1" {
		t.Fatalf("tenant=%q role=%q consumed=%q, want invited-tenant/security_manager/invite-1", tenantID, ts.gotRole, ts.consumedID)
	}

	h, ts = newHandler()
	if _, _, err := h.AcceptInvite(context.Background(), tok, "some-other-invite"); !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("mismatched invite id: err = %v, want ErrInviteNotFound", err)
	}
	other := tok
	other.Login = "someone-else"
	if _, _, err := h.AcceptInvite(context.Background(), other, "invite-1"); !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("other login: err = %v, want ErrInviteNotFound", err)
	}
	extra := tok
	extra.IsAdditionalOrganization = true
	if _, _, err := h.AcceptInvite(context.Background(), extra, "invite-1"); !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("additional-organization token: err = %v, want ErrInviteNotFound", err)
	}
	noEmail := tok
	noEmail.Email = ""
	if _, _, err := h.AcceptInvite(context.Background(), noEmail, "invite-1"); !errors.Is(err, ErrEmailRequired) {
		t.Fatalf("no email: err = %v, want ErrEmailRequired", err)
	}
	if ts.consumedID != "" {
		t.Fatalf("invite consumed (%q) despite refusals", ts.consumedID)
	}
}

func strPtr(s string) *string { return &s }

// githubTestClient rewrites requests to api.github.com/github.com's
// fixed hosts onto srvURL, so fetchIdentity/exchangeCode hit the fake
// server above instead of the real internet.
func githubTestClient(srvURL string) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := url.Parse(srvURL)
			req = req.Clone(req.Context())
			req.URL.Scheme = u.Scheme
			req.URL.Host = u.Host
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
