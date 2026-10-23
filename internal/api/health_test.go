package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestHealthz(t *testing.T) {
	router := NewRouter(Deps{Registry: registry.NewManager()})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
}

type stubReadiness struct{ ok bool }

func (s stubReadiness) Ready(context.Context) bool { return s.ok }

func getPath(t *testing.T, deps Deps, path string) *httptest.ResponseRecorder {
	t.Helper()
	deps.Registry = registry.NewManager()
	rec := httptest.NewRecorder()
	NewRouter(deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestReadyz(t *testing.T) {
	tests := []struct {
		name      string
		readiness ReadinessChecker
		code      int
		body      string
	}{
		{"ready", stubReadiness{ok: true}, http.StatusOK, `{"status":"ok"}`},
		{"not ready", stubReadiness{ok: false}, http.StatusServiceUnavailable, `{"status":"unavailable"}`},
		{"nil checker fails closed", nil, http.StatusServiceUnavailable, `{"status":"unavailable"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := getPath(t, Deps{Readiness: tc.readiness}, "/readyz")
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d", rec.Code, tc.code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tc.body {
				t.Fatalf("body = %s, want %s", got, tc.body)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("Content-Type = %q", ct)
			}
		})
	}
}

// Liveness never depends on readiness: an unready pod must not be restarted.
func TestHealthzIgnoresReadiness(t *testing.T) {
	rec := getPath(t, Deps{Readiness: stubReadiness{ok: false}}, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
