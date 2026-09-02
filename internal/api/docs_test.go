package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// TestDocsRoutes guards /docs's three routes (index page, spec, vendored
// Redoc bundle) — see docs/openapi/embed.go and router.go's registration
// comment for why these are plain routes rather than a UI-library wildcard
// handler.
func TestDocsRoutes(t *testing.T) {
	router := NewRouter(Deps{Registry: registry.NewManager()})

	cases := []struct {
		path        string
		contentType string
	}{
		{"/docs", "text/html; charset=utf-8"},
		{"/docs/openapi.json", "application/json"},
		{"/docs/redoc.standalone.js", "application/javascript"},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if rec.Body.Len() == 0 {
				t.Fatalf("empty body")
			}
			if ct := rec.Header().Get("Content-Type"); ct != tc.contentType {
				t.Fatalf("Content-Type = %q, want %q", ct, tc.contentType)
			}
		})
	}
}
