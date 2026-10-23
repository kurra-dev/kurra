package devlogin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/session"
)

type fakeSessions struct {
	session.Store
	created []string // "userID/tenantID"
	revoked []string
	err     error
}

func (f *fakeSessions) Create(_ context.Context, userID, tenantID, _, _ string, _, _ time.Duration, _ time.Time) (string, session.Session, error) {
	if f.err != nil {
		return "", session.Session{}, f.err
	}
	f.created = append(f.created, userID+"/"+tenantID)
	return "plaintext-session", session.Session{ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (f *fakeSessions) Revoke(_ context.Context, plaintext string) error {
	f.revoked = append(f.revoked, plaintext)
	return nil
}

type fakePersonas struct {
	list []Persona
	err  error
}

func (f fakePersonas) ListPersonas(context.Context) ([]Persona, error) { return f.list, f.err }

var testPersonas = []Persona{
	{UserID: "u-admin", Email: "admin" + PersonaEmailSuffix, TenantID: "t-default", TenantSlug: "default", RoleName: "admin", IsSystem: true},
	{UserID: "u-ro", Email: "reader" + PersonaEmailSuffix, TenantID: "t-default", TenantSlug: "default", RoleName: "reader", IsSystem: true},
}

func newTestRouter(sessions *fakeSessions, personas PersonaStore) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := &Handler{
		Sessions: sessions,
		Personas: personas,
		Config:   Config{UserID: "u-dev", TenantID: "t-default", SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour},
	}
	engine := gin.New()
	h.RegisterRoutes(engine)
	return engine
}

func do(engine *gin.Engine, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == session.CookieName {
			return c
		}
	}
	return nil
}

func TestPersonasHandler_ListsPersonas(t *testing.T) {
	engine := newTestRouter(&fakeSessions{}, fakePersonas{list: testPersonas})

	rec := do(engine, http.MethodGet, "/oauth/devlogin/personas", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Data []Persona `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 2 || body.Data[1].RoleName != "reader" {
		t.Errorf("data = %+v", body.Data)
	}
}

func TestPersonasHandler_EmptyIsArray(t *testing.T) {
	engine := newTestRouter(&fakeSessions{}, fakePersonas{})

	rec := do(engine, http.MethodGet, "/oauth/devlogin/personas", "", nil)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"data":[]}` {
		t.Errorf("body = %s, want {\"data\":[]}", got)
	}
}

func TestSwitchHandler_SignsInAsPersona(t *testing.T) {
	sessions := &fakeSessions{}
	engine := newTestRouter(sessions, fakePersonas{list: testPersonas})

	rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", `{"user_id":"u-ro","tenant_id":"t-default"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(sessions.created) != 1 || sessions.created[0] != "u-ro/t-default" {
		t.Errorf("created = %v", sessions.created)
	}
	c := sessionCookie(rec)
	if c == nil || c.Value != "plaintext-session" || !c.Secure || !c.HttpOnly {
		t.Errorf("cookie = %+v", c)
	}
}

func TestSwitchHandler_RevokesPreviousSession(t *testing.T) {
	sessions := &fakeSessions{}
	engine := newTestRouter(sessions, fakePersonas{list: testPersonas})

	rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", `{"user_id":"u-admin","tenant_id":"t-default"}`,
		&http.Cookie{Name: session.CookieName, Value: "old-session"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(sessions.revoked) != 1 || sessions.revoked[0] != "old-session" {
		t.Errorf("revoked = %v", sessions.revoked)
	}
}

func TestSwitchHandler_RefusesNonPersona(t *testing.T) {
	cases := map[string]string{
		"unknown user":            `{"user_id":"u-real-human","tenant_id":"t-default"}`,
		"known user wrong tenant": `{"user_id":"u-ro","tenant_id":"t-other"}`,
		"missing tenant":          `{"user_id":"u-ro"}`,
		"not json":                `nope`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			sessions := &fakeSessions{}
			engine := newTestRouter(sessions, fakePersonas{list: testPersonas})

			rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", body, nil)
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 404 or 400", rec.Code)
			}
			if len(sessions.created) != 0 || sessionCookie(rec) != nil {
				t.Errorf("a session was issued: created=%v", sessions.created)
			}
		})
	}
}

func TestSwitchHandler_RefusesAnOversizedBody(t *testing.T) {
	sessions := &fakeSessions{}
	engine := newTestRouter(sessions, fakePersonas{list: testPersonas})

	body := `{"user_id":"` + strings.Repeat("a", api.DefaultJSONBodyLimit) + `"}`
	rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", body, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
	if len(sessions.created) != 0 || sessionCookie(rec) != nil {
		t.Errorf("a session was issued: created=%v", sessions.created)
	}
}

func TestSwitchHandler_StoreErrors(t *testing.T) {
	t.Run("list fails", func(t *testing.T) {
		engine := newTestRouter(&fakeSessions{}, fakePersonas{err: errors.New("db down")})
		rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", `{"user_id":"u-ro","tenant_id":"t-default"}`, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})
	t.Run("create fails", func(t *testing.T) {
		engine := newTestRouter(&fakeSessions{err: errors.New("boom")}, fakePersonas{list: testPersonas})
		rec := do(engine, http.MethodPost, "/oauth/devlogin/switch", `{"user_id":"u-ro","tenant_id":"t-default"}`, nil)
		if rec.Code != http.StatusInternalServerError || sessionCookie(rec) != nil {
			t.Errorf("status = %d, cookie = %v", rec.Code, sessionCookie(rec))
		}
	})
}

func TestLoginHandler_StillWorks(t *testing.T) {
	sessions := &fakeSessions{}
	engine := newTestRouter(sessions, fakePersonas{})

	rec := do(engine, http.MethodPost, "/oauth/devlogin/login", `{"username":"`+Username+`","password":"`+Password+`"}`, nil)
	if rec.Code != http.StatusOK || len(sessions.created) != 1 || sessions.created[0] != "u-dev/t-default" {
		t.Errorf("status = %d, created = %v", rec.Code, sessions.created)
	}

	rec = do(engine, http.MethodPost, "/oauth/devlogin/login", `{"username":"`+Username+`","password":"wrong"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("bad password: status = %d, want 401", rec.Code)
	}
}
