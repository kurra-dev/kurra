package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeSwitchSessionStore is a minimal, but stateful, session.Store for
// exercising createTenantSessionHandler — unlike fakeAdminSessionStore
// (used by revokeUserSessionsHandler's tests), Verify here actually
// resolves a plaintext to whatever principal Create (or the test setup)
// associated with it, and Revoke is trackable, since the switch handler
// depends on both round-tripping correctly.
type fakeSwitchSessionStore struct {
	sessions map[string]auth.Principal
	revoked  map[string]bool
	created  []createdSession
	nextID   int
}

type createdSession struct {
	UserID      string
	TenantID    string
	MaxLifetime time.Duration
	AuthTime    time.Time
	// RootUserID is set only when the session was created through
	// CreateDerived (a session derived from another user's sign-in).
	RootUserID string
	Derived    bool
}

func newFakeSwitchSessionStore() *fakeSwitchSessionStore {
	return &fakeSwitchSessionStore{sessions: map[string]auth.Principal{}, revoked: map[string]bool{}}
}

// seed registers plaintext as an already-live session for principal —
// how a test sets up "the session this request is authenticated with."
func (f *fakeSwitchSessionStore) seed(plaintext string, principal auth.Principal) {
	f.sessions[plaintext] = principal
}

func (f *fakeSwitchSessionStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, session.Session, error) {
	return f.record(createdSession{UserID: userID, TenantID: tenantID, MaxLifetime: maxLifetime, AuthTime: authTime})
}

// CreateDerived implements session.DerivedCreator, recording the origin.
func (f *fakeSwitchSessionStore) CreateDerived(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, origin session.Origin) (string, session.Session, error) {
	return f.record(createdSession{UserID: userID, TenantID: tenantID, MaxLifetime: maxLifetime, AuthTime: origin.AuthTime, RootUserID: origin.RootUserID, Derived: true})
}

func (f *fakeSwitchSessionStore) record(c createdSession) (string, session.Session, error) {
	f.nextID++
	plaintext := fmt.Sprintf("sess-%d", f.nextID)
	f.created = append(f.created, c)
	sess := session.Session{ID: plaintext, UserID: c.UserID, TenantID: c.TenantID, ExpiresAt: time.Now().Add(c.MaxLifetime)}
	f.sessions[plaintext] = auth.Principal{UserID: c.UserID, TenantID: c.TenantID}
	return plaintext, sess, nil
}

func (f *fakeSwitchSessionStore) Verify(ctx context.Context, plaintext string) (auth.Principal, error) {
	if f.revoked[plaintext] {
		return auth.Principal{}, session.ErrInvalidSession
	}
	p, ok := f.sessions[plaintext]
	if !ok {
		return auth.Principal{}, session.ErrInvalidSession
	}
	return p, nil
}

func (f *fakeSwitchSessionStore) Revoke(ctx context.Context, plaintext string) error {
	f.revoked[plaintext] = true
	return nil
}

func (f *fakeSwitchSessionStore) RevokeAllForUser(ctx context.Context, userID string) error {
	return nil
}

func (f *fakeSwitchSessionStore) RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error {
	return nil
}

func (f *fakeSwitchSessionStore) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	return nil, nil
}

func (f *fakeSwitchSessionStore) RevokeByID(ctx context.Context, id string) error {
	return nil
}

func (f *fakeSwitchSessionStore) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	return nil
}

var (
	_ session.Store          = (*fakeSwitchSessionStore)(nil)
	_ session.DerivedCreator = (*fakeSwitchSessionStore)(nil)
)

// staticProfiles is a ProfileResolver that finds a profile for the listed users.
type staticProfiles map[string]bool

func (p staticProfiles) ResolveProfile(_ context.Context, userID string) (Profile, bool, error) {
	return Profile{}, p[userID], nil
}

func newSwitchRequest(targetTenantID, cookie string, bearer bool) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+targetTenantID+"/sessions", nil)
	if cookie != "" {
		c.Request.AddCookie(&http.Cookie{Name: session.CookieName, Value: cookie})
	}
	if bearer {
		c.Request.Header.Set("Authorization", "Bearer kurra_something")
	}
	c.Params = gin.Params{{Key: "tenant_id", Value: targetTenantID}}
	return c, rec
}

func TestCreateTenantSessionHandler(t *testing.T) {
	// A shared fixture: org1 has two tenants (t1, t2); org2 has a third
	// (t3), unrelated. The caller ("person@example.com") has ONE
	// organization-scoped User row in org1 (u1, member of both t1 and
	// t2 — a User is organization-scoped now, see tenancy.User's doc, so
	// this is one row with two memberships, not two separate User rows)
	// and a second, entirely unrelated User row in org2 (u3) — the real
	// cross-org account shape, same as someone independently added to a
	// tenant in a second organization.
	newDeps := func() (Deps, *fakeSwitchSessionStore) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Data Team"},
				"t3": {ID: "t3", OrganizationID: "org2", Name: "Other Org's Tenant"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
				"u3": {ID: "u3", OrganizationID: "org2", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true, "u3|t3": true},
		}
		sessions := newFakeSwitchSessionStore()
		sessions.seed("current-session", auth.Principal{UserID: "u1", TenantID: "t1", OrganizationID: "org1"})
		// u1 signed in through GitHub, so its email is a verified one.
		gh := &githubauth.Handler{Store: &fakeGithubIdentityStore{identities: []githubauth.Identity{{ExternalSubject: "42", TenancyUserID: "u1", OrganizationID: "org1"}}}}
		return Deps{Tenancy: tenancyStore, Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{}}, Sessions: sessions, GitHubAuth: gh}, sessions
	}

	t.Run("refuses a cross-org switch when the caller's email is not GitHub-verified", func(t *testing.T) {
		deps, sessions := newDeps()
		// No GitHub identity for u1: e.g. an SSO-asserted or admin-typed email.
		deps.GitHubAuth = &githubauth.Handler{Store: &fakeGithubIdentityStore{}}
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 0 {
			t.Fatalf("sessions created = %+v, want none", sessions.created)
		}
	})

	t.Run("a switched session ends when the session it replaces would have", func(t *testing.T) {
		deps, sessions := newDeps()
		deps.SessionMaxLifetime = 30 * 24 * time.Hour
		sessions.seed("current-session", auth.Principal{UserID: "u1", TenantID: "t1", OrganizationID: "org1", SessionExpiresAt: time.Now().Add(time.Minute)})
		c, rec := newSwitchRequest("t1", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 1 || sessions.created[0].MaxLifetime > time.Minute {
			t.Fatalf("created = %+v, want one session of at most the minute left", sessions.created)
		}
	})

	t.Run("refuses a cross-org switch when an IdP also signs in as the caller", func(t *testing.T) {
		deps, sessions := newDeps()
		deps.SSOProfile = staticProfiles{"u1": true}
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 0 {
			t.Fatalf("sessions created = %+v, want none", sessions.created)
		}
	})

	t.Run("refuses a cross-org switch for an empty email even when another org has an empty-email user", func(t *testing.T) {
		deps, sessions := newDeps()
		tenancyStore := deps.Tenancy.(*fakeAdminTenancyStore)
		tenancyStore.users["u1"] = tenancy.User{ID: "u1", OrganizationID: "org1", Email: ""}
		tenancyStore.users["u3"] = tenancy.User{ID: "u3", OrganizationID: "org2", Email: ""}
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 0 {
			t.Fatalf("sessions created = %+v, want none", sessions.created)
		}
	})

	t.Run("switches into a sibling tenant of the same org", func(t *testing.T) {
		deps, sessions := newDeps()
		c, rec := newSwitchRequest("t2", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		var got sessionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.TenantID != "t2" {
			t.Fatalf("got tenant_id %q, want t2", got.TenantID)
		}
		// Same-org switch reuses the caller's own user_id directly (a User
		// is organization-scoped — see createTenantSessionHandler's doc):
		// no separate per-tenant User row/lookup is involved.
		if len(sessions.created) != 1 || sessions.created[0] != (createdSession{UserID: "u1", TenantID: "t2"}) {
			t.Fatalf("Create calls = %+v, want exactly one for (u1, t2)", sessions.created)
		}
		if !sessions.revoked["current-session"] {
			t.Fatal("expected the previous session to be revoked")
		}
		if rec.Header().Get("Set-Cookie") == "" {
			t.Fatal("expected a Set-Cookie header for the new session")
		}
	})

	t.Run("rejects a missing session cookie", func(t *testing.T) {
		deps, _ := newDeps()
		c, rec := newSwitchRequest("t2", "", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects an invalid session cookie", func(t *testing.T) {
		deps, _ := newDeps()
		c, rec := newSwitchRequest("t2", "not-a-real-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a bearer-token caller outright", func(t *testing.T) {
		deps, _ := newDeps()
		c, rec := newSwitchRequest("t2", "current-session", true)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("switches into a tenant of a DIFFERENT organization when a real account exists there", func(t *testing.T) {
		deps, sessions := newDeps()
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		var got sessionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.TenantID != "t3" {
			t.Fatalf("got tenant_id %q, want t3", got.TenantID)
		}
		// The new session descends from u1's sign-in, so a revoke of u1 reaches it.
		if len(sessions.created) != 1 || sessions.created[0] != (createdSession{UserID: "u3", TenantID: "t3", RootUserID: "u1", Derived: true}) {
			t.Fatalf("Create calls = %+v, want exactly one derived for (u3, t3) rooted at u1", sessions.created)
		}
	})

	t.Run("a session derived from a derived session keeps the original root", func(t *testing.T) {
		deps, sessions := newDeps()
		authTime := time.Now().Add(-time.Minute)
		sessions.seed("current-session", auth.Principal{UserID: "u1", TenantID: "t1", OrganizationID: "org1",
			SessionAuthTime: authTime, SessionRootUserID: "root-user"})
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		want := createdSession{UserID: "u3", TenantID: "t3", AuthTime: authTime, RootUserID: "root-user", Derived: true}
		if len(sessions.created) != 1 || sessions.created[0] != want {
			t.Fatalf("Create calls = %+v, want %+v", sessions.created, want)
		}
	})

	t.Run("fails closed when the session store cannot record a derived session", func(t *testing.T) {
		deps, sessions := newDeps()
		deps.Sessions = struct{ session.Store }{sessions} // hides CreateDerived
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 0 || sessions.revoked["current-session"] {
			t.Fatalf("created %+v, revoked %v; want neither", sessions.created, sessions.revoked)
		}
	})

	t.Run("403s when the caller has no account in the target tenant, same org", func(t *testing.T) {
		deps, _ := newDeps()
		tenancyStore := deps.Tenancy.(*fakeAdminTenancyStore)
		// A fourth tenant in the SAME org, but no user row for this email.
		tenancyStore.tenants["t4"] = tenancy.Tenant{ID: "t4", OrganizationID: "org1", Name: "No Access"}
		c, rec := newSwitchRequest("t4", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("403s when the caller has no account in a tenant of a different org", func(t *testing.T) {
		deps, _ := newDeps()
		tenancyStore := deps.Tenancy.(*fakeAdminTenancyStore)
		// Cross-org resolution is keyed on the ORGANIZATION now (see
		// GetUserByEmail's doc), not the specific target tenant — org2
		// itself already has a matching account (u3), so a different org2
		// tenant wouldn't exercise "no account in this org" at all. Use a
		// third, totally unrelated organization instead.
		tenancyStore.tenants["t5"] = tenancy.Tenant{ID: "t5", OrganizationID: "org3", Name: "Unrelated Org, No Access"}
		c, rec := newSwitchRequest("t5", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("switches via a direct Membership when no per-tenant tenancy.User row exists", func(t *testing.T) {
		// Under the org-scoped User redesign, this is simply the ordinary
		// same-org path: a User is organization-scoped (see
		// tenancy.User's doc), so the caller's own user_id is reused for
		// any tenant of their own organization once a live Membership
		// exists — there's never a separate per-tenant User row to look
		// up in the first place.
		deps, sessions := newDeps()
		tenancyStore := deps.Tenancy.(*fakeAdminTenancyStore)
		tenancyStore.tenants["t6"] = tenancy.Tenant{ID: "t6", OrganizationID: "org1", Name: "Widget Co Production"}
		tenancyStore.memberships["u1|t6"] = true
		c, rec := newSwitchRequest("t6", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(sessions.created) != 1 || sessions.created[0] != (createdSession{UserID: "u1", TenantID: "t6"}) {
			t.Fatalf("Create calls = %+v, want exactly one for (u1, t6) — reusing the caller's own user_id", sessions.created)
		}
	})

	t.Run("404s a nonexistent target tenant", func(t *testing.T) {
		deps, _ := newDeps()
		c, rec := newSwitchRequest("does-not-exist", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestListMyTenantsInOrgHandler(t *testing.T) {
	newRequest := func(orgID string) (*gin.Context, *httptest.ResponseRecorder) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/"+orgID+"/tenants/mine", nil)
		c.Params = gin.Params{{Key: "org_id", Value: orgID}}
		return c, rec
	}

	t.Run("returns every tenant of my org where my email has an account", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Data Team"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
		}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1", UserID: "u1"})

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 2 {
			t.Fatalf("got %+v, want 2 tenants", got.Data)
		}
	})

	t.Run("unions in a tenant reached only via a direct Membership, no per-tenant tenancy.User row", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t6": {ID: "t6", OrganizationID: "org1", Name: "Membership Only"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t6": true},
		}
		deps := Deps{Tenancy: tenancyStore}

		c, rec := newRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1", UserID: "u1"})

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		ids := map[string]bool{}
		for _, t := range got.Data {
			ids[t.ID] = true
		}
		if len(got.Data) != 2 || !ids["t1"] || !ids["t6"] {
			t.Fatalf("got %+v, want exactly [t1, t6]", got.Data)
		}
	})

	t.Run("returns every account-matched tenant of a DIFFERENT organization than the caller's current one", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t3": {ID: "t3", OrganizationID: "org2", Name: "Other Org's Tenant"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
				"u3": {ID: "u3", OrganizationID: "org2", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u3|t3": true},
		}
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{
			identities: []githubauth.Identity{{ExternalSubject: "42", TenancyUserID: "u1", OrganizationID: "org1"}},
		}}}

		// The caller's CURRENT session is org1/t1, but they're asking
		// about org2 — a real cross-org account (u3) still resolves.
		c, rec := newRequest("org2")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1", UserID: "u1"})

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 1 || got.Data[0].ID != "t3" {
			t.Fatalf("got %+v, want exactly [t3]", got.Data)
		}
	})

	t.Run("a caller whose email is not GitHub-verified gets no cross-org tenants", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t3": {ID: "t3", OrganizationID: "org2", Name: "Other Org's Tenant"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
				"u3": {ID: "u3", OrganizationID: "org2", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u3|t3": true},
		}
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{}}}

		c, rec := newRequest("org2")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1", UserID: "u1"})

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 0 {
			t.Fatalf("got %+v, want an empty list", got.Data)
		}
	})

	t.Run("an unattributed bearer token asking about a different org gets an empty list, not its own tenant", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{}}
		c, rec := newRequest("org2")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1"}) // no UserID

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 0 {
			t.Fatalf("got %+v, want an empty list", got.Data)
		}
	})

	t.Run("an unattributed bearer token gets back only its own tenant", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
			},
		}
		deps := Deps{Tenancy: tenancyStore}
		c, rec := newRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", TenantID: "t1"}) // no UserID

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			Data []tenancy.Tenant `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Data) != 1 || got.Data[0].ID != "t1" {
			t.Fatalf("got %+v, want exactly [t1]", got.Data)
		}
	})
}

func (f *fakeSwitchSessionStore) LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// canMatchAcrossOrgs requires the acting session's lineage to be no older than
// the GitHub identity it would match on. A session that predates the identity
// (an onboarding pivot through a freshly minted identity) and a bearer token
// (no lineage at all) are both refused the cross-org match. Regression guard
// for the 2026-10-19c security audit Findings 1 and 3.
func TestCanMatchAcrossOrgs_RequiresSessionNoOlderThanIdentity(t *testing.T) {
	identityCreated := time.Now()
	deps := Deps{GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{
		identities: []githubauth.Identity{{TenancyUserID: "u1", OrganizationID: "org1", CreatedAt: identityCreated}},
	}}}
	me := tenancy.User{ID: "u1", OrganizationID: "org1", Email: "person@example.com"}

	cases := []struct {
		name            string
		sessionAuthTime time.Time
		want            bool
	}{
		{"session newer than identity matches", identityCreated.Add(time.Second), true},
		{"session older than identity is blocked", identityCreated.Add(-time.Second), false},
		{"bearer token with no lineage is blocked", time.Time{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := canMatchAcrossOrgs(context.Background(), deps, me, tc.sessionAuthTime)
			if err != nil {
				t.Fatalf("canMatchAcrossOrgs: %v", err)
			}
			if ok != tc.want {
				t.Fatalf("canMatchAcrossOrgs = %v, want %v", ok, tc.want)
			}
		})
	}
}

// A user with no GitHub identity never matches cross-org, however new the
// session.
func TestCanMatchAcrossOrgs_NoIdentityNeverMatches(t *testing.T) {
	deps := Deps{GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{}}}
	me := tenancy.User{ID: "u1", OrganizationID: "org1", Email: "person@example.com"}
	if ok, err := canMatchAcrossOrgs(context.Background(), deps, me, time.Now()); err != nil || ok {
		t.Fatalf("canMatchAcrossOrgs = %v, %v, want false, nil", ok, err)
	}
}
