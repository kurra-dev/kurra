package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// requireRetryAfter fails t unless got is a jittered Retry-After of want: from
// want to one and a half times it, in whole seconds.
func requireRetryAfter(t *testing.T, got, want time.Duration) {
	t.Helper()
	ceil := func(d time.Duration) time.Duration {
		return max((d+time.Second-1)/time.Second*time.Second, time.Second)
	}
	if got < ceil(want) || got > ceil(want+want/2) || got%time.Second != 0 {
		t.Fatalf("Retry-After = %s, want %s to %s", got, ceil(want), ceil(want+want/2))
	}
}

// A Retry-After is never before the wait it stands for, and the clients
// refused together are told different ones.
func TestJitteredRetryAfter_SpreadsFromTheWaitUp(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 200 {
		got := cache.JitteredRetryAfter(10 * time.Second)
		requireRetryAfter(t, got, 10*time.Second)
		seen[got] = true
	}
	if len(seen) < 3 {
		t.Fatalf("200 refusals were told only %d different Retry-Afters", len(seen))
	}
	if got := cache.JitteredRetryAfter(0); got != time.Second {
		t.Fatalf("no wait: %s, want 1s", got)
	}
}

// A request kurra held back is answered 503 with its Retry-After spread once,
// from the base the refusal carries: a queueing refusal's never past a
// minute, the open breaker's never past five, and the rate limit's turn
// however far.
func TestHandleFetchError_BusyIsSpreadOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
	retryAfter := func(busy *cache.ErrUpstreamBusy) time.Duration {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/npm/left-pad", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		handleFetchError(c, Deps{}, art, fmt.Errorf("cache: fetch upstream: %w", busy))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		secs, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil {
			t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
		}
		return time.Duration(secs) * time.Second
	}
	seen := map[time.Duration]bool{}
	for range 100 {
		got := retryAfter(&cache.ErrUpstreamBusy{Artifact: art, RetryAfter: 10 * time.Second, Reason: "upstream_queue_wait"})
		requireRetryAfter(t, got, 10*time.Second)
		seen[got] = true
	}
	if len(seen) < 3 {
		t.Fatalf("100 refusals were told only %d different Retry-Afters", len(seen))
	}
	for _, tc := range []struct {
		reason       string
		base, atMost time.Duration
	}{
		{"wait_estimate", 50 * time.Second, time.Minute},
		{"upstream_queue_wait", time.Minute, time.Minute},
		{cache.RefusedUnavailable, 4 * time.Minute, 5 * time.Minute},
		{cache.RefusedRateLimit, 100 * time.Second, 150 * time.Second},
	} {
		for range 50 {
			got := retryAfter(&cache.ErrUpstreamBusy{Artifact: art, RetryAfter: tc.base, Reason: tc.reason})
			if got < tc.base || got > tc.atMost {
				t.Fatalf("%s from %s: Retry-After %s, want %s to %s", tc.reason, tc.base, got, tc.base, tc.atMost)
			}
		}
	}
}
