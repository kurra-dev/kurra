package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/therealgambo/cachegate/internal/registry"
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
