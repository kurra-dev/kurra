package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeMyTokenStore is a real-enough-to-test-filtering auth.TokenStore:
// ListTokens actually honors filter.CreatedBy, unlike fakeAdminTokenStore
// above (which every existing admin-route test is fine with staying
// shallow for).
type fakeMyTokenStore struct {
	tokens []auth.Token
	nextID int
}

func (f *fakeMyTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	f.nextID++
	tok := auth.Token{ID: "tok" + string(rune('0'+f.nextID)), TenantID: tenantID, Name: name, Role: role, CreatedBy: createdBy, Plaintext: "kurra_test"}
	f.tokens = append(f.tokens, tok)
	return tok, nil
}
func (f *fakeMyTokenStore) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	tok, err := f.CreateToken(ctx, tenantID, name, role, createdBy)
	tok.ExpiresAt = expiresAt
	tok.Scope = scope
	f.tokens[len(f.tokens)-1] = tok
	return tok, err
}
func (f *fakeMyTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	return auth.Principal{}, auth.ErrInvalidToken
}
func (f *fakeMyTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error {
	for i, t := range f.tokens {
		if t.ID == id && t.TenantID == tenantID {
			f.tokens = append(f.tokens[:i], f.tokens[i+1:]...)
			return nil
		}
	}
	return nil
}
func (f *fakeMyTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	var out []auth.Token
	for _, t := range f.tokens {
		if t.TenantID != tenantID {
			continue
		}
		if filter.CreatedBy != "" && t.CreatedBy != filter.CreatedBy {
			continue
		}
		out = append(out, t)
	}
	return auth.TokenPage{Records: out}, nil
}

func TestCreateMyTokenHandler(t *testing.T) {
	t.Run("mints a token attributed to and scoped at the caller's own role", func(t *testing.T) {
		tokens := &fakeMyTokenStore{}
		deps := Deps{Tokens: tokens}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]any{"name": "My laptop", "permissions": rbactest.Keys(rbac.PermissionOCIPull)}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RolePublisher,
			Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionOCIPublish, rbac.PermissionTokensSelf)})

		createMyTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store on a response carrying a token", cc)
		}
		if len(tokens.tokens) != 1 {
			t.Fatalf("expected exactly one token minted, got %d", len(tokens.tokens))
		}
		got := tokens.tokens[0]
		if got.CreatedBy != "u1" || got.Role != tenancy.RolePublisher {
			t.Fatalf("token = %+v, want created_by=u1 role=publisher", got)
		}
		if len(got.Scope.Permissions) != 1 || got.Scope.Permissions[0] != string(rbac.PermissionOCIPull) {
			t.Fatalf("scope = %+v, want only the pull permission (the caller also holds publish)", got.Scope)
		}
	})

	t.Run("refuses a permission the caller does not hold", func(t *testing.T) {
		tokens := &fakeMyTokenStore{}
		rec := postMyToken(t, Deps{Tokens: tokens}, map[string]any{"name": "n", "permissions": rbactest.Keys(rbac.PermissionOCIPull, rbac.PermissionOCIPublish)})
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("no token may be minted on an escalation")
		}
	})

	t.Run("requires at least one permission", func(t *testing.T) {
		for name, perms := range map[string][]string{"none": nil, "empty": {}, "blank": {""}} {
			tokens := &fakeMyTokenStore{}
			rec := postMyToken(t, Deps{Tokens: tokens}, map[string]any{"name": "n", "permissions": perms})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("%s: status = %d body %s, want 422", name, rec.Code, rec.Body)
			}
			if len(tokens.tokens) != 0 {
				t.Fatalf("%s: a token was minted", name)
			}
		}
	})

	t.Run("a bearer token needs tokens write to mint another", func(t *testing.T) {
		mint := func(perms map[string]struct{}) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]any{"name": "n", "permissions": rbactest.Keys(rbac.PermissionOCIPull)}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", TokenID: "tok-parent", Permissions: perms})
			createMyTokenHandler(Deps{Tokens: &fakeMyTokenStore{}})(c)
			return rec
		}
		if rec := mint(rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)); rec.Code != http.StatusForbidden {
			t.Fatalf("token without tokens write: status = %d, want 403", rec.Code)
		}
		if rec := mint(rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf, rbac.PermissionTokensWrite)); rec.Code != http.StatusCreated {
			t.Fatalf("token with tokens write: status = %d body %s, want 201", rec.Code, rec.Body)
		}
	})

	t.Run("rejects an empty name", func(t *testing.T) {
		deps := Deps{Tokens: &fakeMyTokenStore{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]string{"name": ""}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RolePublisher})

		createMyTokenHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestListMyTokensHandler(t *testing.T) {
	t.Run("single tenant", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t1", Name: "Mine", CreatedBy: "u1"},
			{ID: "tok2", TenantID: "t1", Name: "Theirs", CreatedBy: "u2"},
		}}
		// A User is organization-scoped now (see tenancy.User's doc):
		// reachableTenantsForIdentity resolves purely from
		// principal.UserID + memberships, no per-tenant User row lookup
		// at all — the fake's users map isn't even consulted here.
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/tokens", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyTokensHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if want := `"id":"tok1"`; !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("body = %s, want it to contain %s", rec.Body.String(), want)
		}
		if got := rec.Body.String(); strings.Contains(got, `"id":"tok2"`) {
			t.Fatalf("body = %s, should not contain another user's token", got)
		}
	})

	t.Run("aggregates across every tenant of my organization where my identity has an account", func(t *testing.T) {
		// Under the org-scoped User redesign, the SAME user_id (u1) is
		// the caller's identity in every tenant of its organization — no
		// more distinct per-tenant ids like the old "u1-t2". Aggregation
		// is now a live-membership + CreatedBy=principal.UserID filter,
		// not an email match across separate per-tenant User rows.
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t1", Name: "In tenant one", CreatedBy: "u1"},
			{ID: "tok2", TenantID: "t2", Name: "In tenant two", CreatedBy: "u1"},
			{ID: "tok3", TenantID: "t2", Name: "Someone else's in tenant two", CreatedBy: "u2"},
			{ID: "tok4", TenantID: "t3", Name: "Different org entirely", CreatedBy: "u1"},
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Prod"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Staging"},
				"t3": {ID: "t3", OrganizationID: "org-other", Name: "Unrelated"},
			},
			// t3 belongs to a different organization — ListTenantsForUserInOrg
			// never even considers it, regardless of membership, so tok4
			// must never surface even though it's also "created by" u1.
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/tokens", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyTokensHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"id":"tok1"`) || !strings.Contains(body, `"id":"tok2"`) {
			t.Fatalf("body = %s, want tokens from both of my tenants in the org", body)
		}
		if strings.Contains(body, `"id":"tok3"`) {
			t.Fatalf("body = %s, should not contain another user's token even in a shared tenant", body)
		}
		if strings.Contains(body, `"id":"tok4"`) {
			t.Fatalf("body = %s, should not cross the organization boundary", body)
		}
		if !strings.Contains(body, `"tenant_name":"Prod"`) || !strings.Contains(body, `"tenant_name":"Staging"`) {
			t.Fatalf("body = %s, want each token's real tenant_name attached, never a raw tenant_id", body)
		}
	})

	t.Run("cross-tenant membership without a separate User row is also aggregated", func(t *testing.T) {
		// Every tenant of the caller's organization is now reached this
		// way — a User row is organization-scoped, so there's never a
		// separate per-tenant User row to begin with (see
		// reachableTenantsForIdentity's doc); a live Membership is the
		// only thing that ties principal.UserID to t2 here.
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t1", Name: "Home tenant", CreatedBy: "u1"},
			{ID: "tok2", TenantID: "t2", Name: "Joined via onboarding", CreatedBy: "u1"},
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Home"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "New org tenant"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/tokens", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyTokensHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"id":"tok1"`) || !strings.Contains(body, `"id":"tok2"`) {
			t.Fatalf("body = %s, want tokens from both my home tenant and the one reached via direct membership", body)
		}
		if !strings.Contains(body, `"tenant_name":"Home"`) || !strings.Contains(body, `"tenant_name":"New org tenant"`) {
			t.Fatalf("body = %s, want the membership-only tenant's real name attached too", body)
		}
	})

	t.Run("unattributed bearer token is refused", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t1", Name: "Bootstrap"},
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/tokens", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1"})

		listMyTokensHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestRevokeMyTokenHandler(t *testing.T) {
	t.Run("revokes one of my own tokens", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{{ID: "tok1", TenantID: "t1", CreatedBy: "u1"}}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s someone else's token rather than revoking it", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{{ID: "tok2", TenantID: "t1", CreatedBy: "u2"}}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok2", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok2"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tokens.tokens) != 1 {
			t.Fatalf("expected the other user's token to survive, got %d tokens left", len(tokens.tokens))
		}
	})

	t.Run("revokes a token minted under a sibling tenant of the same organization", func(t *testing.T) {
		// Same user_id (u1) in both tenants — a User row is
		// organization-scoped now, see tenancy.User's doc.
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t2", CreatedBy: "u1"},
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1"},
				"t2": {ID: "t2", OrganizationID: "org1"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tokens.tokens) != 0 {
			t.Fatalf("expected the sibling-tenant token to be revoked, got %d left", len(tokens.tokens))
		}
	})

	t.Run("404s a token in a different organization entirely", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{
			{ID: "tok1", TenantID: "t3", CreatedBy: "u1"},
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1"},
				"t3": {ID: "t3", OrganizationID: "org-other"},
			},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tokens.tokens) != 1 {
			t.Fatalf("expected the other org's token to survive untouched, got %d left", len(tokens.tokens))
		}
	})
}

func TestListMySessionsHandler(t *testing.T) {
	sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
		"sess1": {ID: "sess1", UserID: "u1", UserAgent: "Chrome on macOS"},
		"sess2": {ID: "sess2", UserID: "u1", UserAgent: "Safari on iOS"},
		"sess3": {ID: "sess3", UserID: "u2", UserAgent: "someone else's"},
	}}
	deps := Deps{Sessions: sessions}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/sessions", nil)
	c.Set(principalContextKey, auth.Principal{UserID: "u1", SessionID: "sess1"})

	listMySessionsHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"id":"sess1"`) || !strings.Contains(body, `"id":"sess2"`) {
		t.Fatalf("body = %s, want both of my sessions listed", body)
	}
	if strings.Contains(body, `"id":"sess3"`) {
		t.Fatalf("body = %s, should not list another user's session", body)
	}
	if !strings.Contains(body, `"sess1","user_agent":"Chrome on macOS","ip":"","created_at":"0001-01-01T00:00:00Z","last_seen_at":"0001-01-01T00:00:00Z","is_current":true`) {
		t.Fatalf("body = %s, want sess1 marked is_current", body)
	}
}

func TestRevokeMySessionHandler(t *testing.T) {
	t.Run("logs out another one of my sessions", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"sess1": {ID: "sess1", UserID: "u1"},
			"sess2": {ID: "sess2", UserID: "u1"},
		}}
		deps := Deps{Sessions: sessions}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions/sess2", nil)
		c.Params = gin.Params{{Key: "session_id", Value: "sess2"}}
		c.Set(principalContextKey, auth.Principal{UserID: "u1", SessionID: "sess1"})

		revokeMySessionHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if _, ok := sessions.sessions["sess2"]; ok {
			t.Fatal("expected sess2 to be revoked")
		}
		if _, ok := sessions.sessions["sess1"]; !ok {
			t.Fatal("expected sess1 (the current session) to survive")
		}
	})

	t.Run("403s an attempt to log out my own current session this way", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"sess1": {ID: "sess1", UserID: "u1"},
		}}
		deps := Deps{Sessions: sessions}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions/sess1", nil)
		c.Params = gin.Params{{Key: "session_id", Value: "sess1"}}
		c.Set(principalContextKey, auth.Principal{UserID: "u1", SessionID: "sess1"})

		revokeMySessionHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s a session_id that isn't one of mine", func(t *testing.T) {
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"sess-other": {ID: "sess-other", UserID: "u2"},
		}}
		deps := Deps{Sessions: sessions}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions/sess-other", nil)
		c.Params = gin.Params{{Key: "session_id", Value: "sess-other"}}
		c.Set(principalContextKey, auth.Principal{UserID: "u1", SessionID: "sess1"})

		revokeMySessionHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestRevokeMyOtherSessionsHandler(t *testing.T) {
	sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
		"sess1": {ID: "sess1", UserID: "u1"},
		"sess2": {ID: "sess2", UserID: "u1"},
		"sess3": {ID: "sess3", UserID: "u1"},
		"other": {ID: "other", UserID: "u2"},
	}}
	deps := Deps{Sessions: sessions}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions", nil)
	c.Set(principalContextKey, auth.Principal{UserID: "u1", SessionID: "sess1"})

	revokeMyOtherSessionsHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if _, ok := sessions.sessions["sess1"]; !ok {
		t.Fatal("expected my current session to survive")
	}
	if _, ok := sessions.sessions["sess2"]; ok {
		t.Fatal("expected sess2 to be revoked")
	}
	if _, ok := sessions.sessions["sess3"]; ok {
		t.Fatal("expected sess3 to be revoked")
	}
	if _, ok := sessions.sessions["other"]; !ok {
		t.Fatal("expected another user's session to be untouched")
	}
}

// exceptCalls records each (user, except) RevokeAllForUserExcept was given.
type exceptCalls struct {
	fakeAdminSessionStore
	calls [][2]string
}

func (e *exceptCalls) RevokeAllForUserExcept(_ context.Context, userID, exceptID string) error {
	e.calls = append(e.calls, [2]string{userID, exceptID})
	return nil
}

// From a session derived in another organization, "log out my other sessions"
// also reaches the sign-in it descends from, keeping the current session.
func TestRevokeMyOtherSessionsHandler_FollowsTheSessionRoot(t *testing.T) {
	for name, tc := range map[string]struct {
		principal auth.Principal
		want      [][2]string
	}{
		"its own root":      {auth.Principal{UserID: "u1", SessionID: "s1", SessionRootUserID: "u1"}, [][2]string{{"u1", "s1"}}},
		"no recorded root":  {auth.Principal{UserID: "u1", SessionID: "s1"}, [][2]string{{"u1", "s1"}}},
		"a derived session": {auth.Principal{UserID: "u2", SessionID: "s1", SessionRootUserID: "u1"}, [][2]string{{"u2", "s1"}, {"u1", "s1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			sessions := &exceptCalls{}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions", nil)
			c.Set(principalContextKey, tc.principal)

			revokeMyOtherSessionsHandler(Deps{Sessions: sessions})(c)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
			}
			if fmt.Sprint(sessions.calls) != fmt.Sprint(tc.want) {
				t.Fatalf("calls = %v, want %v", sessions.calls, tc.want)
			}
		})
	}
}

func TestMySelfServiceHandlers_RecordAudit(t *testing.T) {
	t.Run("create my token", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tokens: &fakeMyTokenStore{}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]any{"name": "My laptop", "permissions": rbactest.Keys(rbac.PermissionOCIPull)}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RolePublisher, Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)})

		createMyTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "u1" || got.Action != audit.ActionTokenCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=u1 action=%s tenant_id=t1", got, audit.ActionTokenCreate)
		}
	})

	t.Run("revoke my token", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		tokens := &fakeMyTokenStore{tokens: []auth.Token{{ID: "tok1", TenantID: "t1", CreatedBy: "u1"}}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{Tokens: tokens, Tenancy: tenancyStore, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTokenRevoke {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTokenRevoke)
		}
	})

	t.Run("revoke one of my sessions", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"sess1": {ID: "sess1", UserID: "u1"},
			"sess2": {ID: "sess2", UserID: "u1"},
		}}
		deps := Deps{Sessions: sessions, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions/sess2", nil)
		c.Params = gin.Params{{Key: "session_id", Value: "sess2"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", SessionID: "sess1"})

		revokeMySessionHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionSessionRevoke {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionSessionRevoke)
		}
	})

	t.Run("revoke my other sessions", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"sess1": {ID: "sess1", UserID: "u1"},
			"sess2": {ID: "sess2", UserID: "u1"},
		}}
		deps := Deps{Sessions: sessions, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/sessions", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", SessionID: "sess1"})

		revokeMyOtherSessionsHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionSessionRevokeAll {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionSessionRevokeAll)
		}
	})
}

func (f *fakeMyTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// fakeMyActivityStore is a real-enough-to-test-pagination audit.Store:
// ListForTenant honors Actor/Action/From/To/Cursor/Limit with the exact
// same keyset semantics (created_at DESC, id DESC, "(created_at, id) <
// cursor") as the real internal/audit/postgres.Store, and
// ListDistinctActions matches its contract too — unlike fakeAuditStore
// in audit_events_test.go (which only needs to record what it was
// called with for that file's tenant-wide-trail tests). This is what
// lets TestListMyActivityHandler_DeepPagination actually exercise
// mergeActivityPage's k-way merge against realistic multi-page,
// multi-tenant behavior instead of a single canned response.
type fakeMyActivityStore struct {
	events []audit.Event // each must have a unique, valid-UUID ID — see newFakeActivityEvent
}

func (f *fakeMyActivityStore) Record(context.Context, audit.Event) error {
	panic("not used by listMyActivityHandler")
}

func (f *fakeMyActivityStore) ListForTenant(_ context.Context, tenantID string, filter audit.Filter) (audit.Page, error) {
	var matched []audit.Event
	for _, e := range f.events {
		if e.TenantID != tenantID {
			continue
		}
		if filter.Actor != "" && e.Actor != filter.Actor {
			continue
		}
		if filter.Action != "" && e.Action != filter.Action {
			continue
		}
		if !filter.From.IsZero() && e.CreatedAt.Before(filter.From) {
			continue
		}
		if !filter.To.IsZero() && e.CreatedAt.After(filter.To) {
			continue
		}
		matched = append(matched, e)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID > matched[j].ID
	})

	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return audit.Page{}, err
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return audit.Page{}, pagination.ErrInvalidCursor
		}
		var after []audit.Event
		for _, e := range matched {
			if e.CreatedAt.Before(createdAt) || (e.CreatedAt.Equal(createdAt) && e.ID < id) {
				after = append(after, e)
			}
		}
		matched = after
	}

	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	hasMore := len(matched) > limit
	if hasMore {
		matched = matched[:limit]
	}
	page := audit.Page{Rows: matched, HasMore: hasMore}
	if hasMore {
		last := matched[len(matched)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (f *fakeMyActivityStore) ListDistinctActions(_ context.Context, tenantID string, filter audit.Filter) ([]string, error) {
	set := map[string]struct{}{}
	for _, e := range f.events {
		if e.TenantID != tenantID {
			continue
		}
		if filter.Actor != "" && e.Actor != filter.Actor {
			continue
		}
		if !filter.From.IsZero() && e.CreatedAt.Before(filter.From) {
			continue
		}
		if !filter.To.IsZero() && e.CreatedAt.After(filter.To) {
			continue
		}
		set[e.Action] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out, nil
}

func (f *fakeMyActivityStore) ListForOrganization(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used by listMyActivityHandler")
}

func (f *fakeMyActivityStore) ListForOrgTenants(context.Context, string, []string, bool, audit.Filter) (audit.Page, error) {
	panic("not used by listMyActivityHandler")
}

func (f *fakeMyActivityStore) ListDistinctActionsForOrgTenants(context.Context, string, []string, bool, audit.Filter) ([]string, error) {
	panic("not used by listMyActivityHandler")
}

var _ audit.Store = (*fakeMyActivityStore)(nil)

// newFakeActivityEvent stamps a real random UUID into ID, since
// fakeMyActivityStore's cursor semantics (like the real store's)
// require one — see pagination.DecodeUUIDTiebreak.
func newFakeActivityEvent(tenantID, actor, action string, createdAt time.Time) audit.Event {
	return audit.Event{ID: uuid.NewString(), TenantID: tenantID, Actor: actor, Action: action, CreatedAt: createdAt}
}

func TestListMyActivityHandler(t *testing.T) {
	t.Run("single tenant, own events only", func(t *testing.T) {
		e1 := newFakeActivityEvent("t1", "u1", "tenant.update", time.Now())
		e1.Detail = "renamed"
		e2 := newFakeActivityEvent("t1", "u2", "tenant.delete", time.Now())
		e2.Detail = "someone else's"
		store := &fakeMyActivityStore{events: []audit.Event{e1, e2}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"action":"tenant.update"`) {
			t.Fatalf("body = %s, want my own event", body)
		}
		if strings.Contains(body, `"action":"tenant.delete"`) {
			t.Fatalf("body = %s, should not contain another user's activity", body)
		}
		if !strings.Contains(body, `"tenant_name":"Default"`) {
			t.Fatalf("body = %s, want the real tenant_name attached, never a raw tenant_id", body)
		}
		if !strings.Contains(body, `"available_actions":["tenant.update"]`) {
			t.Fatalf("body = %s, want available_actions scoped to my own events only", body)
		}
	})

	t.Run("aggregates across every tenant of my organization where my identity has an account", func(t *testing.T) {
		store := &fakeMyActivityStore{events: []audit.Event{
			newFakeActivityEvent("t1", "u1", "walk.a", time.Now()),
			newFakeActivityEvent("t2", "u1", "walk.b", time.Now()),
			newFakeActivityEvent("t3", "u1", "walk.c", time.Now()), // different org
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{
				"t1": {ID: "t1", OrganizationID: "org1", Name: "Prod"},
				"t2": {ID: "t2", OrganizationID: "org1", Name: "Staging"},
				"t3": {ID: "t3", OrganizationID: "org-other", Name: "Unrelated"},
			},
			memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
		}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"action":"walk.a"`) || !strings.Contains(body, `"action":"walk.b"`) {
			t.Fatalf("body = %s, want activity from both of my tenants in the org", body)
		}
		if strings.Contains(body, `"action":"walk.c"`) {
			t.Fatalf("body = %s, should not cross the organization boundary", body)
		}
	})

	t.Run("newest first, and has_more with a resumable cursor once the merge exceeds the requested limit", func(t *testing.T) {
		now := time.Now()
		store := &fakeMyActivityStore{events: []audit.Event{
			newFakeActivityEvent("t1", "u1", "walk.old", now.Add(-time.Hour)),
			newFakeActivityEvent("t1", "u1", "walk.new", now),
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity?limit=1", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"action":"walk.new"`) {
			t.Fatalf("body = %s, want the single newest row kept", body)
		}
		if strings.Contains(body, `"action":"walk.old"`) {
			t.Fatalf("body = %s, want the older row held back for the next page", body)
		}
		if !strings.Contains(body, `"has_more":true`) {
			t.Fatalf("body = %s, want has_more=true", body)
		}

		var parsed struct {
			Meta myActivityMeta `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if parsed.Meta.NextCursor == "" {
			t.Fatalf("want a non-empty next_cursor when has_more is true")
		}

		// Following the cursor must surface the older row next.
		rec2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(rec2)
		c2.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity?limit=1&cursor="+parsed.Meta.NextCursor, nil)
		c2.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c2)

		if rec2.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec2.Code, rec2.Body.String())
		}
		body2 := rec2.Body.String()
		if !strings.Contains(body2, `"action":"walk.old"`) {
			t.Fatalf("page 2 body = %s, want the older row now", body2)
		}
		if !strings.Contains(body2, `"has_more":false`) {
			t.Fatalf("page 2 body = %s, want has_more=false — nothing left", body2)
		}
	})

	t.Run("action/from/to filters narrow the feed", func(t *testing.T) {
		now := time.Now()
		store := &fakeMyActivityStore{events: []audit.Event{
			newFakeActivityEvent("t1", "u1", "walk.a", now.Add(-time.Hour)),
			newFakeActivityEvent("t1", "u1", "walk.b", now),
		}}
		tenancyStore := &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Default"}},
			memberships: map[string]bool{"u1|t1": true},
		}
		deps := Deps{AuditStore: store, Tenancy: tenancyStore}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity?action=walk.a", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c)

		body := rec.Body.String()
		if !strings.Contains(body, `"action":"walk.a"`) || strings.Contains(body, `"action":"walk.b"`) {
			t.Fatalf("body = %s, want only walk.a", body)
		}

		rec2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(rec2)
		c2.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity?from="+now.Add(-time.Minute).UTC().Format(time.RFC3339), nil)
		c2.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c2)

		body2 := rec2.Body.String()
		if strings.Contains(body2, `"action":"walk.a"`) || !strings.Contains(body2, `"action":"walk.b"`) {
			t.Fatalf("body = %s, want only walk.b (from bound excludes the hour-old row)", body2)
		}
	})

	t.Run("400s a malformed from", func(t *testing.T) {
		deps := Deps{AuditStore: &fakeMyActivityStore{}, Tenancy: &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
		}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity?from=not-a-date", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("unattributed bearer token sees an empty feed, never every actor's events", func(t *testing.T) {
		store := &fakeMyActivityStore{events: []audit.Event{
			newFakeActivityEvent("t1", "u1", "walk.a", time.Now()),
			newFakeActivityEvent("t1", "u2", "walk.b", time.Now()),
		}}
		deps := Deps{AuditStore: store, Tenancy: &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
		}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1"})

		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []myActivityRow `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 0 {
			t.Fatalf("body.Data = %+v, want empty — an unattributed caller has no identity to filter by", body.Data)
		}
	})

	t.Run("degrades to an empty feed when AuditStore is unconfigured", func(t *testing.T) {
		deps := Deps{}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/activity", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})

		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"data":[]`) {
			t.Fatalf("body = %s, want an empty data array", rec.Body.String())
		}
	})
}

// TestListMyActivityHandler_DeepPagination is the correctness proof
// for mergeActivityPage's k-way merge (see activity_cursor.go's doc):
// two tenants, 30 events apiece with deliberately interleaved
// timestamps (so neither tenant's contribution is ever fully drained
// before the other's), walked a page (size 5) at a time through the
// real HTTP handler until has_more is false. Every event must appear
// exactly once, and the whole walk must come back strictly newest
// first — proof that no row is skipped or duplicated across the
// merge, not just that some single page comes back plausible.
func TestListMyActivityHandler_DeepPagination(t *testing.T) {
	const perTenant = 30
	base := time.Now()
	var events []audit.Event
	wantIDs := map[string]bool{}
	for i := 0; i < perTenant; i++ {
		// Interleaved: t1's events land on even ticks, t2's on odd —
		// neither tenant's supply is ever exhausted well before the
		// other's, which is exactly the case a naive implementation
		// (e.g. one that drains one source before touching the next)
		// would get wrong.
		e1 := newFakeActivityEvent("t1", "u1", "walk.t1", base.Add(time.Duration(2*i)*time.Second))
		e2 := newFakeActivityEvent("t2", "u1", "walk.t2", base.Add(time.Duration(2*i+1)*time.Second))
		events = append(events, e1, e2)
		wantIDs[e1.ID] = true
		wantIDs[e2.ID] = true
	}
	store := &fakeMyActivityStore{events: events}
	tenancyStore := &fakeAdminTenancyStore{
		tenants: map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Name: "One"},
			"t2": {ID: "t2", OrganizationID: "org1", Name: "Two"},
		},
		memberships: map[string]bool{"u1|t1": true, "u1|t2": true},
	}
	deps := Deps{AuditStore: store, Tenancy: tenancyStore}

	const pageSize = 5
	gotIDs := map[string]bool{}
	var prevCreatedAt time.Time
	cursor := ""
	pages := 0
	for {
		pages++
		if pages > 2*perTenant { // guard against a non-terminating walk
			t.Fatalf("more than %d pages walked for %d total events — not terminating", pages, 2*perTenant)
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		url := fmt.Sprintf("/api/v1/me/activity?limit=%d", pageSize)
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		c.Request = httptest.NewRequest(http.MethodGet, url, nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u1"})
		listMyActivityHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("page %d: status = %d, want 200 (body: %s)", pages, rec.Code, rec.Body.String())
		}
		var parsed struct {
			Data []myActivityRow `json:"data"`
			Meta myActivityMeta  `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("page %d: unmarshal: %v", pages, err)
		}

		for _, row := range parsed.Data {
			key := row.TenantName + "|" + row.Action + "|" + row.CreatedAt.Format(time.RFC3339Nano)
			if gotIDs[key] {
				t.Fatalf("page %d: row duplicated across the walk: %+v", pages, row)
			}
			gotIDs[key] = true
			if !prevCreatedAt.IsZero() && row.CreatedAt.After(prevCreatedAt) {
				t.Fatalf("page %d: ordering violated — %+v came after a newer row already returned", pages, row)
			}
			prevCreatedAt = row.CreatedAt
		}

		if !parsed.Meta.HasMore {
			if parsed.Meta.NextCursor != "" {
				t.Fatalf("page %d: has_more is false but next_cursor = %q, want empty", pages, parsed.Meta.NextCursor)
			}
			break
		}
		if parsed.Meta.NextCursor == "" {
			t.Fatalf("page %d: has_more is true but next_cursor is empty", pages)
		}
		cursor = parsed.Meta.NextCursor
	}

	if len(gotIDs) != 2*perTenant {
		t.Fatalf("collected %d distinct rows across the whole walk, want %d — some row was skipped", len(gotIDs), 2*perTenant)
	}
	if pages < perTenant/pageSize {
		t.Fatalf("walked only %d pages for %d events at page size %d — suspiciously few, did pagination even engage?", pages, 2*perTenant, pageSize)
	}
}
