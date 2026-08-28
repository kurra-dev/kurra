package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/quota"
	"github.com/therealgambo/cachegate/internal/registry"
)

// TestHandleFetchError_QuotaExhausted checks that
// cache.ErrUpstreamQuotaExhausted (D6) maps to a 429 with Retry-After and
// X-RateLimit-* headers, the same shape tenantRateLimit's own 429s use —
// see writeRateLimited.
func TestHandleFetchError_QuotaExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine"}
	err := &cache.ErrUpstreamQuotaExhausted{
		Artifact: art,
		Quota:    quota.Quota{Limit: 100, Remaining: 0, ResetAt: time.Now().Add(90 * time.Second)},
	}

	if ok := handleFetchError(c, art, err); ok {
		t.Fatal("handleFetchError = true (continue), want false")
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if got := rec.Header().Get("X-RateLimit-Limit"); got != "100" {
		t.Fatalf("X-RateLimit-Limit = %q, want %q", got, "100")
	}
	if got := rec.Header().Get("X-RateLimit-Remaining"); got != "0" {
		t.Fatalf("X-RateLimit-Remaining = %q, want %q", got, "0")
	}
	if got := rec.Header().Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("Retry-After = %q, want a positive value (~90s)", got)
	}
}

// TestHandleFetchError_QuotaExhausted_PastResetStillRejectsWithZeroWait
// covers the edge case where ResetAt has already passed by the time the
// response is written (a slow request racing the reset) — Retry-After
// must clamp to 0, not go negative.
func TestHandleFetchError_QuotaExhausted_PastResetStillRejectsWithZeroWait(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine"}
	err := &cache.ErrUpstreamQuotaExhausted{
		Artifact: art,
		Quota:    quota.Quota{Limit: 100, Remaining: 0, ResetAt: time.Now().Add(-time.Second)},
	}

	handleFetchError(c, art, err)
	if got := rec.Header().Get("Retry-After"); got != "0" {
		t.Fatalf("Retry-After = %q, want %q", got, "0")
	}
}
