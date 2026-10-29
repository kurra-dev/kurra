package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"

	"github.com/kurra-dev/kurra/internal/registry"
)

// A tenant whose storage could not be resolved is told to retry, not that it
// has no bucket.
func TestHandleFetchError_StorageUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/npm/left-pad/-/left-pad-1.0.0.tgz", nil)
	withTestPrincipal(c)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", UpstreamID: "u1"}

	err := fmt.Errorf("%w: %w", cache.ErrStorageUnavailable, errors.New("connection refused"))
	if ok := handleFetchError(c, Deps{}, art, err); ok {
		t.Fatal("handleFetchError = true (continue), want false")
	}
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q; want 503 with a Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if strings.Contains(rec.Body.String(), BucketNotConfiguredMessage) {
		t.Fatalf("body = %q: an outage must not say the tenant has no storage", rec.Body.String())
	}
}

// TestHandleFetchError_QuotaExhausted checks that
// cache.ErrUpstreamQuotaExhausted maps to a 429 with Retry-After and
// X-RateLimit-* headers, the same shape TenantRateLimit's own 429s use —
// see writeRateLimited.
func TestHandleFetchError_QuotaExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine"}
	err := &cache.ErrUpstreamQuotaExhausted{
		Artifact: art,
		Quota:    cache.UpstreamQuotaSnapshot{Limit: 100, Remaining: 0, ResetAt: time.Now().Add(90 * time.Second)},
	}

	if ok := handleFetchError(c, Deps{}, art, err); ok {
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
		Quota:    cache.UpstreamQuotaSnapshot{Limit: 100, Remaining: 0, ResetAt: time.Now().Add(-time.Second)},
	}

	handleFetchError(c, Deps{}, art, err)
	if got := rec.Header().Get("Retry-After"); got != "0" {
		t.Fatalf("Retry-After = %q, want %q", got, "0")
	}
}
