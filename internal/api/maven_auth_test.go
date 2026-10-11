package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
)

// authTestEngine mounts mw in front of a handler answering 200 "ok".
func authTestEngine(mw gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Any("/*path", mw, func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	return engine
}

func authTestTokens() *fakeOCITokenStore {
	return &fakeOCITokenStore{validToken: "kurra_secret", principal: auth.Principal{TenantID: "t1"}}
}

// captureLogs routes slog's default logger into a buffer for the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func doAuthRequest(engine *gin.Engine, method, path string, setup func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if setup != nil {
		setup(req)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestMavenAuth_ChallengeAndBasic(t *testing.T) {
	logs := captureLogs(t)
	engine := authTestEngine(withMavenAuth(authTestTokens(), nil))

	t.Run("no credentials gets 401 with Basic challenge", func(t *testing.T) {
		rec := doAuthRequest(engine, http.MethodGet, "/org/x/1/x-1.pom", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
			t.Fatalf("WWW-Authenticate = %q", got)
		}
	})

	t.Run("valid Basic password succeeds", func(t *testing.T) {
		rec := doAuthRequest(engine, http.MethodGet, "/org/x/1/x-1.pom", func(r *http.Request) {
			r.SetBasicAuth("ci", "kurra_secret")
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("invalid Basic password is 401 with challenge and no echo", func(t *testing.T) {
		rec := doAuthRequest(engine, http.MethodGet, "/org/x/1/x-1.pom", func(r *http.Request) {
			r.SetBasicAuth("ci", "kurra_wrong")
		})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
			t.Fatalf("WWW-Authenticate = %q", got)
		}
		if strings.Contains(rec.Body.String(), "kurra_wrong") {
			t.Fatal("response body echoes the presented token")
		}
	})

	if strings.Contains(logs.String(), "kurra_secret") || strings.Contains(logs.String(), "kurra_wrong") {
		t.Fatal("token appeared in logs")
	}
}

// The shared withToken stays challenge-free so PyPI/Helm/rpm 401s are unchanged.
func TestBasicAuth_NoChallengeOutsideMaven(t *testing.T) {
	engine := authTestEngine(WithBasicAuth(authTestTokens(), nil))
	rec := doAuthRequest(engine, http.MethodGet, "/simple/x/", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != "" {
		t.Fatalf("WWW-Authenticate = %q, want none", got)
	}
}
