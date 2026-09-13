package quota

import (
	"net/http"
	"testing"
	"time"
)

func headers(pairs ...string) http.Header {
	h := make(http.Header)
	for i := 0; i+1 < len(pairs); i += 2 {
		h.Set(pairs[i], pairs[i+1])
	}
	return h
}

func TestParseDockerHubHeaders_HealthyResponse(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := headers("RateLimit-Limit", "100;w=21600", "RateLimit-Remaining", "88;w=21600")

	q, ok := ParseDockerHubHeaders(h, now)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if q.Limit != 100 || q.Remaining != 88 {
		t.Fatalf("Limit=%d Remaining=%d, want 100/88", q.Limit, q.Remaining)
	}
	wantReset := now.Add(21600 * time.Second)
	if !q.ResetAt.Equal(wantReset) {
		t.Fatalf("ResetAt = %v, want %v (window from RateLimit-Limit, no Retry-After present)", q.ResetAt, wantReset)
	}
	if !q.ObservedAt.Equal(now) {
		t.Fatalf("ObservedAt = %v, want %v", q.ObservedAt, now)
	}
}

func TestParseDockerHubHeaders_ThrottledResponsePrefersRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := headers(
		"RateLimit-Limit", "100;w=21600",
		"RateLimit-Remaining", "0;w=21600",
		"Retry-After", "300",
	)

	q, ok := ParseDockerHubHeaders(h, now)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if q.Remaining != 0 {
		t.Fatalf("Remaining = %d, want 0", q.Remaining)
	}
	// Retry-After (300s) is the more precise signal — must win over the
	// 21600s window, which just says how long the window *is*, not when
	// it started.
	wantReset := now.Add(300 * time.Second)
	if !q.ResetAt.Equal(wantReset) {
		t.Fatalf("ResetAt = %v, want %v (Retry-After should take precedence over the window)", q.ResetAt, wantReset)
	}
}

func TestParseDockerHubHeaders_NoRelevantHeaders(t *testing.T) {
	now := time.Now()
	h := headers("Content-Type", "application/json")

	_, ok := ParseDockerHubHeaders(h, now)
	if ok {
		t.Fatal("ok = true for a response with none of the Docker Hub quota headers, want false")
	}
}

func TestParseDockerHubHeaders_MalformedNeverErrors(t *testing.T) {
	now := time.Now()
	cases := []http.Header{
		headers("RateLimit-Limit", "not-a-number"),
		headers("RateLimit-Remaining", ";w=abc"),
		headers("Retry-After", "not-a-number"),
		headers("Retry-After", "-5"),
	}
	for _, h := range cases {
		if _, ok := ParseDockerHubHeaders(h, now); ok {
			t.Fatalf("ParseDockerHubHeaders(%v) = ok, want ok=false for malformed input", h)
		}
	}
}

func TestParseDockerHubHeaders_RetryAfterAloneIsEnough(t *testing.T) {
	now := time.Now()
	h := headers("Retry-After", "60")

	q, ok := ParseDockerHubHeaders(h, now)
	if !ok {
		t.Fatal("ok = false, want true — Retry-After alone should be a recognized signal")
	}
	if !q.ResetAt.Equal(now.Add(60 * time.Second)) {
		t.Fatalf("ResetAt = %v, want now+60s", q.ResetAt)
	}
}
