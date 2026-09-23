package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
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
	tok := auth.Token{ID: "tok" + string(rune('0'+f.nextID)), TenantID: tenantID, Name: name, Role: role, CreatedBy: createdBy, Plaintext: "cg_test"}
	f.tokens = append(f.tokens, tok)
	return tok, nil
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
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]string{"name": "My laptop"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RoleMember})

		createMyTokenHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tokens.tokens) != 1 {
			t.Fatalf("expected exactly one token minted, got %d", len(tokens.tokens))
		}
		got := tokens.tokens[0]
		if got.CreatedBy != "u1" || got.Role != tenancy.RoleMember {
			t.Fatalf("token = %+v, want created_by=u1 role=member", got)
		}
	})

	t.Run("rejects an empty name", func(t *testing.T) {
		deps := Deps{Tokens: &fakeMyTokenStore{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]string{"name": ""}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RoleMember})

		createMyTokenHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestListMyTokensHandler(t *testing.T) {
	tokens := &fakeMyTokenStore{tokens: []auth.Token{
		{ID: "tok1", TenantID: "t1", Name: "Mine", CreatedBy: "u1"},
		{ID: "tok2", TenantID: "t1", Name: "Theirs", CreatedBy: "u2"},
	}}
	deps := Deps{Tokens: tokens}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/tokens", nil)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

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
}

func TestRevokeMyTokenHandler(t *testing.T) {
	t.Run("revokes one of my own tokens", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{{ID: "tok1", TenantID: "t1", CreatedBy: "u1"}}}
		deps := Deps{Tokens: tokens}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok1", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s someone else's token rather than revoking it", func(t *testing.T) {
		tokens := &fakeMyTokenStore{tokens: []auth.Token{{ID: "tok2", TenantID: "t1", CreatedBy: "u2"}}}
		deps := Deps{Tokens: tokens}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/me/tokens/tok2", nil)
		c.Params = gin.Params{{Key: "token_id", Value: "tok2"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		revokeMyTokenHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tokens.tokens) != 1 {
			t.Fatalf("expected the other user's token to survive, got %d tokens left", len(tokens.tokens))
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

func (f *fakeMyTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
