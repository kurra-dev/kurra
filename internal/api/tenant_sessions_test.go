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
	UserID   string
	TenantID string
}

func newFakeSwitchSessionStore() *fakeSwitchSessionStore {
	return &fakeSwitchSessionStore{sessions: map[string]auth.Principal{}, revoked: map[string]bool{}}
}

// seed registers plaintext as an already-live session for principal —
// how a test sets up "the session this request is authenticated with."
func (f *fakeSwitchSessionStore) seed(plaintext string, principal auth.Principal) {
	f.sessions[plaintext] = principal
}

func (f *fakeSwitchSessionStore) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration) (string, session.Session, error) {
	f.nextID++
	plaintext := fmt.Sprintf("sess-%d", f.nextID)
	f.created = append(f.created, createdSession{UserID: userID, TenantID: tenantID})
	sess := session.Session{ID: plaintext, UserID: userID, TenantID: tenantID, ExpiresAt: time.Now().Add(maxLifetime)}
	f.sessions[plaintext] = auth.Principal{UserID: userID, TenantID: tenantID}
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

func (f *fakeSwitchSessionStore) ListSessionsForUser(ctx context.Context, userID string) ([]session.Session, error) {
	return nil, nil
}

func (f *fakeSwitchSessionStore) RevokeByID(ctx context.Context, id string) error {
	return nil
}

func (f *fakeSwitchSessionStore) RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error {
	return nil
}

var _ session.Store = (*fakeSwitchSessionStore)(nil)

func newSwitchRequest(targetTenantID, cookie string, bearer bool) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+targetTenantID+"/sessions", nil)
	if cookie != "" {
		c.Request.AddCookie(&http.Cookie{Name: session.CookieName, Value: cookie})
	}
	if bearer {
		c.Request.Header.Set("Authorization", "Bearer cg_something")
	}
	c.Params = gin.Params{{Key: "tenant_id", Value: targetTenantID}}
	return c, rec
}

func TestCreateTenantSessionHandler(t *testing.T) {
	// A shared fixture: org1 has two tenants (t1, t2); org2 has a third
	// (t3), unrelated. The caller ("person@example.com") has accounts
	// in t1 (their current tenant) and t2, but not t3.
	newDeps := func() (Deps, *fakeSwitchSessionStore) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Platform Team"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Data Team"},
				"t3": {ID: "t3", OrganizationID: "org2", Name: "Other Org's Tenant"},
			},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", TenantID: "t1", Email: "person@example.com"},
				"u2": {ID: "u2", TenantID: "t2", Email: "person@example.com"},
			},
		}
		sessions := newFakeSwitchSessionStore()
		sessions.seed("current-session", auth.Principal{UserID: "u1", TenantID: "t1", OrganizationID: "org1"})
		return Deps{Tenancy: tenancyStore, Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{}}, Sessions: sessions}, sessions
	}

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
		if len(sessions.created) != 1 || sessions.created[0] != (createdSession{UserID: "u2", TenantID: "t2"}) {
			t.Fatalf("Create calls = %+v, want exactly one for (u2, t2)", sessions.created)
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

	t.Run("404s a target tenant in a different organization, not 403", func(t *testing.T) {
		deps, _ := newDeps()
		c, rec := newSwitchRequest("t3", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("403s when the caller has no account in the target tenant", func(t *testing.T) {
		deps, _ := newDeps()
		tenancyStore := deps.Tenancy.(*fakeAdminTenancyStore)
		// A third tenant in the SAME org, but no user row for this email.
		tenancyStore.tenants["t4"] = tenancy.Tenant{ID: "t4", OrganizationID: "org1", Name: "No Access"}
		c, rec := newSwitchRequest("t4", "current-session", false)

		createTenantSessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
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
				"u1": {ID: "u1", TenantID: "t1", Email: "person@example.com"},
				"u2": {ID: "u2", TenantID: "t2", Email: "person@example.com"},
			},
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

	t.Run("rejects a mismatched organization", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{}}
		c, rec := newRequest("org1")
		c.Set(principalContextKey, auth.Principal{OrganizationID: "other-org"})

		listMyTenantsInOrgHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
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
