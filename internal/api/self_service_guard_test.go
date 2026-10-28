package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// bearerTokens is a token store whose VerifyToken answers from a fixed map,
// over fakeMyTokenStore's token bookkeeping.
type bearerTokens struct {
	*fakeMyTokenStore
	principals map[string]auth.Principal
}

func (s bearerTokens) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	if p, ok := s.principals[plaintext]; ok {
		return p, nil
	}
	return auth.Principal{}, auth.ErrInvalidToken
}

// meRouterEnv is the full router with u1's browser session ("sess-u1"), a
// token holding only npm:pull on one registry ("narrow") and a token holding
// tenants:read ("tenants-read"), all of them u1's.
type meRouterEnv struct {
	router   http.Handler
	tokens   *fakeMyTokenStore
	sessions *fakeSwitchSessionStore
}

func newMeRouterEnv(t *testing.T) *meRouterEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := &fakeMyTokenStore{tokens: []auth.Token{
		{ID: "tokOwnerOther", TenantID: "t1", CreatedBy: "u1", Name: "owner's other token"},
		{ID: "tokNarrow", TenantID: "t1", CreatedBy: "u1", Name: "narrow"},
		{ID: "tokTenantsRead", TenantID: "t1", CreatedBy: "u1", Name: "tenants-read"},
	}}
	base := auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1",
		Role: tenancy.RolePublisher, RoleID: "publisher", OwnerRoleID: "publisher",
	}
	narrow := base
	narrow.TokenID = "tokNarrow"
	narrow.TokenPermissions = rbactest.Set(rbac.PermissionNPMPull)
	narrow.RegistryScope = auth.RegistryScopeSelected
	narrow.RegistryIDs = map[string]struct{}{"r1": {}}
	tenantsRead := base
	tenantsRead.TokenID = "tokTenantsRead"
	tenantsRead.TokenPermissions = rbactest.Set(rbac.PermissionTenantsRead)

	sessions := newFakeSwitchSessionStore()
	sessions.seed("sess-u1", base)

	router := NewRouter(Deps{
		Tokens:             bearerTokens{tokens, map[string]auth.Principal{"narrow": narrow, "tenants-read": tenantsRead}},
		PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
		Sessions:           sessions,
		Tenancy: &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
			memberships: map[string]bool{"u1|t1": true},
		},
		AuditStore: &fakeMyActivityStore{},

		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	})
	return &meRouterEnv{router: router, tokens: tokens, sessions: sessions}
}

func (e *meRouterEnv) do(method, path, bearer string, cookie bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess-u1"})
		req.Header.Set(session.CSRFHeaderName, "1")
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

// A token holding only npm:pull on one registry must not reach its owner's
// self-service surface (token and session management, activity, invites),
// with or without a session cookie riding along.
func TestMeRoutes_RefuseNarrowScopedToken(t *testing.T) {
	for _, withCookie := range []bool{false, true} {
		env := newMeRouterEnv(t)
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/me/tokens"},
			{http.MethodDelete, "/api/v1/me/tokens/tokOwnerOther"},
			{http.MethodGet, "/api/v1/me/sessions"},
			{http.MethodDelete, "/api/v1/me/sessions"},
			{http.MethodDelete, "/api/v1/me/sessions/sess-other"},
			{http.MethodGet, "/api/v1/me/activity"},
			{http.MethodGet, "/api/v1/me/invites"},
			{http.MethodPost, "/api/v1/me/invites/inv1/accept"},
			{http.MethodPost, "/api/v1/me/invites/inv1/decline"},
			{http.MethodGet, "/api/v1/organizations"},
			{http.MethodGet, "/api/v1/organizations/org1/tenants/mine"},
		} {
			if rec := env.do(tc.method, tc.path, "narrow", withCookie); rec.Code != http.StatusForbidden {
				t.Errorf("cookie=%v %s %s with a pull-only token = %d, want 403", withCookie, tc.method, tc.path, rec.Code)
			}
		}
		if len(env.tokens.tokens) != 3 {
			t.Errorf("cookie=%v: tokens left = %d, want 3", withCookie, len(env.tokens.tokens))
		}
	}
}

func TestMeRoutes_SessionReachesSelfService(t *testing.T) {
	env := newMeRouterEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/v1/me/tokens", http.StatusOK},
		{http.MethodGet, "/api/v1/me/sessions", http.StatusOK},
		{http.MethodGet, "/api/v1/me/activity", http.StatusOK},
		{http.MethodGet, "/api/v1/me/invites", http.StatusOK},
		{http.MethodGet, "/api/v1/organizations", http.StatusOK},
		{http.MethodGet, "/api/v1/organizations/org1/tenants/mine", http.StatusOK},
		{http.MethodDelete, "/api/v1/me/sessions", http.StatusNoContent},
		{http.MethodDelete, "/api/v1/me/tokens/tokOwnerOther", http.StatusNoContent},
	} {
		if rec := env.do(tc.method, tc.path, "", true); rec.Code != tc.want {
			t.Errorf("%s %s with a session = %d body %s, want %d", tc.method, tc.path, rec.Code, rec.Body, tc.want)
		}
	}
}

// A bearer token may always revoke the token it is using, and no other
// without tokens:self.
func TestMeRoutes_BearerMayRevokeItself(t *testing.T) {
	env := newMeRouterEnv(t)
	if rec := env.do(http.MethodDelete, "/api/v1/me/tokens/tokOwnerOther", "tenants-read", false); rec.Code != http.StatusForbidden {
		t.Errorf("revoking another token = %d, want 403", rec.Code)
	}
	if rec := env.do(http.MethodDelete, "/api/v1/me/tokens/tokTenantsRead", "tenants-read", false); rec.Code != http.StatusNoContent {
		t.Errorf("revoking its own token = %d body %s, want 204", rec.Code, rec.Body)
	}
	if rec := env.do(http.MethodDelete, "/api/v1/me/tokens/tokNarrow", "narrow", false); rec.Code != http.StatusNoContent {
		t.Errorf("revoking its own token (registry-limited) = %d body %s, want 204", rec.Code, rec.Body)
	}
	if len(env.tokens.tokens) != 1 || env.tokens.tokens[0].ID != "tokOwnerOther" {
		t.Errorf("tokens left = %+v, want only tokOwnerOther", env.tokens.tokens)
	}
}

// Listing and revoking one's own tokens with a bearer needs tokens:self, which
// reader, publisher and admin hold and auditor and security_manager do not; a
// session of any role is admitted.
func TestSystemRoles_OwnTokensBearerNeedsTokensSelf(t *testing.T) {
	env := newSystemRoleEnv(t)
	holds := map[tenancy.Role]bool{tenancy.RoleAdmin: true, tenancy.RolePublisher: true, tenancy.RoleReader: true}
	for _, role := range systemRoles {
		for _, tc := range []struct {
			method, path string
			ok           int
		}{
			{http.MethodGet, "/api/v1/me/tokens", http.StatusOK},
			{http.MethodDelete, "/api/v1/me/tokens/x", http.StatusNotFound},
		} {
			want := tc.ok
			if !holds[role] {
				want = http.StatusForbidden
			}
			if rec := env.bearer(tc.method, tc.path, role, nil); rec.Code != want {
				t.Errorf("%s bearer %s %s = %d body %s, want %d", role, tc.method, tc.path, rec.Code, rec.Body, want)
			}
			if rec := env.session(tc.method, tc.path, role, nil); rec.Code != tc.ok {
				t.Errorf("%s session %s %s = %d body %s, want %d", role, tc.method, tc.path, rec.Code, rec.Body, tc.ok)
			}
		}
	}
}

// Sessions, activity and invites are for the signed-in person: a bearer token
// is refused whatever role it carries.
func TestSystemRoles_SessionOnlySelfService(t *testing.T) {
	env := newSystemRoleEnv(t)
	for _, role := range systemRoles {
		for _, tc := range []struct {
			method, path string
			ok           int
		}{
			{http.MethodGet, "/api/v1/me/sessions", http.StatusOK},
			{http.MethodDelete, "/api/v1/me/sessions", http.StatusNoContent},
			{http.MethodDelete, "/api/v1/me/sessions/x", http.StatusNotFound},
			{http.MethodGet, "/api/v1/me/activity", http.StatusOK},
			{http.MethodGet, "/api/v1/me/invites", http.StatusOK},
		} {
			if rec := env.bearer(tc.method, tc.path, role, nil); rec.Code != http.StatusForbidden {
				t.Errorf("%s bearer %s %s = %d, want 403", role, tc.method, tc.path, rec.Code)
			}
			if rec := env.session(tc.method, tc.path, role, nil); rec.Code != tc.ok {
				t.Errorf("%s session %s %s = %d body %s, want %d", role, tc.method, tc.path, rec.Code, rec.Body, tc.ok)
			}
		}
	}
}

// The routes whose handlers (not middleware) refuse a bearer token.
func TestRouteWalk_HandlerRefusedBearerRoutes(t *testing.T) {
	env := newRouteWalkEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/api/v1/me/organizations/onboarding-token", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/tenants/" + walkTenant + "/sessions", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/me/invites/x/accept", http.StatusForbidden},
		{http.MethodPost, "/api/v1/me/invites/x/decline", http.StatusForbidden},
	} {
		if rec := env.call(tc.method, tc.path, "Bearer "+walkToken); rec.Code != tc.want {
			t.Errorf("%s %s with a bearer token = %d body %s, want %d", tc.method, tc.path, rec.Code, rec.Body, tc.want)
		}
	}
}

func TestRequireSessionGuards(t *testing.T) {
	with := func(perms map[string]struct{}) auth.Principal {
		return auth.Principal{TenantID: "t1", UserID: "u1", TokenID: "tok1", Permissions: perms}
	}
	cases := []struct {
		name    string
		session bool
		p       auth.Principal
		perm    rbac.Permission
		want    int
	}{
		{"session passes", true, with(nil), rbac.PermissionTokensSelf, http.StatusOK},
		{"bearer with the key passes", false, with(rbactest.Set(rbac.PermissionTokensSelf)), rbac.PermissionTokensSelf, http.StatusOK},
		{"bearer without the key", false, with(rbactest.Set(rbac.PermissionNPMPull)), rbac.PermissionTokensSelf, http.StatusForbidden},
		{"bearer with nil permissions", false, with(nil), rbac.PermissionTokensSelf, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set(principalContextKey, tc.p)
				if tc.session {
					c.Set(sessionAuthContextKey, true)
				}
			})
			ok := func(c *gin.Context) { c.Status(http.StatusOK) }
			engine.GET("/or-perm", requireSessionOrPermission(tc.perm), ok)
			engine.GET("/session", requireSession, ok)
			engine.DELETE("/own/:token_id", requireSessionOrOwnToken(tc.perm), ok)

			get := func(method, path string) int {
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
				return rec.Code
			}
			if got := get(http.MethodGet, "/or-perm"); got != tc.want {
				t.Errorf("requireSessionOrPermission = %d, want %d", got, tc.want)
			}
			wantSession := http.StatusForbidden
			if tc.session {
				wantSession = http.StatusOK
			}
			if got := get(http.MethodGet, "/session"); got != wantSession {
				t.Errorf("requireSession = %d, want %d", got, wantSession)
			}
			if got := get(http.MethodDelete, "/own/other"); got != tc.want {
				t.Errorf("requireSessionOrOwnToken (other token) = %d, want %d", got, tc.want)
			}
			if got := get(http.MethodDelete, "/own/tok1"); got != http.StatusOK {
				t.Errorf("requireSessionOrOwnToken (own token) = %d, want 200", got)
			}
		})
	}
}

// Only the cookie branch of withAdminAuth marks a request as a session, and a
// cookie cannot upgrade a bearer request.
func TestWithAdminAuth_SessionFlag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokens := newFakeTokenStore()
	tokens.tokens["tok"] = auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin"}
	sessions := newFakeSwitchSessionStore()
	sessions.seed("sess", auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin"})
	engine := gin.New()
	engine.Use(withAdminAuth(tokens, sessions, NewPermissionResolver(rbactest.NewStore(), nil)))
	engine.GET("/x", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"session": authenticatedBySession(c)})
	})

	for _, tc := range []struct {
		name          string
		bearer        string
		cookie        bool
		wantCode      int
		wantSessionIn string
	}{
		{"cookie only", "", true, http.StatusOK, `{"session":true}`},
		{"bearer only", "tok", false, http.StatusOK, `{"session":false}`},
		{"bearer and cookie", "tok", true, http.StatusOK, `{"session":false}`},
		{"invalid bearer and cookie", "bad", true, http.StatusUnauthorized, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		if tc.bearer != "" {
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		if tc.cookie {
			req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess"})
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.wantCode)
			continue
		}
		if tc.wantSessionIn != "" && rec.Body.String() != tc.wantSessionIn {
			t.Errorf("%s: body = %s, want %s", tc.name, rec.Body, tc.wantSessionIn)
		}
	}
}
