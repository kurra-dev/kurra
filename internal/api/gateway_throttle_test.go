package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestHandleFetchError_UpstreamThrottle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}

	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantRetry  string
	}{
		{"upstream 429", &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusTooManyRequests, RetryAfter: 30 * time.Second}, http.StatusTooManyRequests, "30"},
		{"upstream 503 without Retry-After", &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusServiceUnavailable}, http.StatusServiceUnavailable, "1"},
		{"backoff window", &cache.ErrUpstreamBackoff{Artifact: art, StatusCode: http.StatusTooManyRequests, RetryAfter: 2500 * time.Millisecond}, http.StatusTooManyRequests, "3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/npm/left-pad", nil)
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

			if handleFetchError(c, Deps{}, art, fmt.Errorf("wrapped: %w", tc.err)) {
				t.Fatal("handleFetchError = true, want false")
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := rec.Header().Get("Retry-After"); got != tc.wantRetry {
				t.Fatalf("Retry-After = %q, want %q", got, tc.wantRetry)
			}
		})
	}
}
