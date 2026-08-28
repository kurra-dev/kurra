package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/ratelimit"
)

// newRateLimitTestRouter builds a minimal engine mirroring the real
// with*Auth -> tenantRateLimit -> handler chain router.go wires up, so
// tenantRateLimit is exercised through a real gin dispatch rather than
// called directly.
func newRateLimitTestRouter(deps Deps, principal auth.Principal) *gin.Engine {
	engine := gin.New()
	engine.GET("/test",
		func(c *gin.Context) { c.Set(principalContextKey, principal) }, // stand-in for a with*Auth middleware
		tenantRateLimit(deps),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)
	return engine
}

// fakeSettingsResolver is a fixed-response cache.SettingsResolver.
type fakeSettingsResolver struct {
	settings map[string]any
	err      error
}

func (f fakeSettingsResolver) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	return f.settings, f.err
}

func TestTenantRateLimit_AllowsUnderLimit(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 10,
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestTenantRateLimit_RejectsOverRPS_429WithRetryAfterHeader(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("1st request: status = %d, want 200 (within burst)", rec.Code)
	}

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("2nd request: status = %d, want 429 (burst exhausted)", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra == "" {
		t.Fatal("expected a Retry-After header on a 429")
	}
	if lim := rec.Header().Get("X-RateLimit-Limit"); lim != "1" {
		t.Fatalf("X-RateLimit-Limit = %q, want %q", lim, "1")
	}
}

func TestTenantRateLimit_RejectsOverConcurrency_429(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 1,
	}
	// Occupy the tenant's only concurrency slot directly, standing in for
	// another in-flight request.
	_, release := deps.RateLimitConcurrency.TryAcquire("t1", 1)
	defer release()

	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra != "1" {
		t.Fatalf("Retry-After = %q, want %q (fixed floor — no fixed schedule for a freed slot)", ra, "1")
	}
}

func TestTenantRateLimit_ReleasesConcurrencySlotAfterHandlerReturns(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 1,
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("1st request: status = %d, want 200", rec.Code)
	}

	// A second, sequential request must still succeed — the first request's
	// slot should have been released once its handler returned, not held
	// for the life of the ConcurrencyLimiter.
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("2nd request: status = %d, want 200 (slot should have been released)", rec.Code)
	}
}

func TestTenantRateLimit_TenantsAreIndependent(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 1,
	}
	// Exhaust tenant t1's only slot; tenant t2 must be unaffected.
	_, release := deps.RateLimitConcurrency.TryAcquire("t1", 1)
	defer release()

	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t2"})
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (t2 has its own budget, independent of t1)", rec.Code)
	}
}

func TestTenantRateLimit_SettingsOverrideDefaults(t *testing.T) {
	deps := Deps{
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		// Deliberately generous defaults — if the settings override below
		// weren't applied, both requests would pass.
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 100,
		Gateway: &cache.Gateway{
			Settings: fakeSettingsResolver{settings: map[string]any{
				"rate_limit_rps":   1.0,
				"rate_limit_burst": 1.0,
			}},
		},
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("1st request: status = %d, want 200 (within the overridden burst of 1)", rec.Code)
	}

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("2nd request: status = %d, want 429 — the tenant's Settings override (burst 1) should have applied over the generous default (100)", rec.Code)
	}
}

func TestTenantRateLimit_SettingsLookupErrorFallsBackToDefaults(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 100,
		Gateway: &cache.Gateway{
			Settings: fakeSettingsResolver{err: errors.New("settings store unavailable")},
		},
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 — a settings lookup error should fall back to the generous defaults, not fail the request", rec.Code)
	}
}

func TestResolveTenantLimits(t *testing.T) {
	cases := []struct {
		name         string
		settings     map[string]any
		wantRPS      float64
		wantBurst    int
		wantConc     int
		defaultRPS   float64
		defaultBurst int
		defaultConc  int
	}{
		{
			name:       "valid override",
			settings:   map[string]any{"rate_limit_rps": 50.0, "rate_limit_burst": 100.0, "rate_limit_concurrency": 25.0},
			defaultRPS: 1, defaultBurst: 1, defaultConc: 1,
			wantRPS: 50, wantBurst: 100, wantConc: 25,
		},
		{
			name:       "missing keys fall back to defaults",
			settings:   map[string]any{},
			defaultRPS: 20, defaultBurst: 40, defaultConc: 20,
			wantRPS: 20, wantBurst: 40, wantConc: 20,
		},
		{
			name:       "wrong JSON type falls back to default",
			settings:   map[string]any{"rate_limit_rps": "fast", "rate_limit_burst": true, "rate_limit_concurrency": nil},
			defaultRPS: 20, defaultBurst: 40, defaultConc: 20,
			wantRPS: 20, wantBurst: 40, wantConc: 20,
		},
		{
			name:       "explicit 0 overrides and disables, not treated as missing",
			settings:   map[string]any{"rate_limit_rps": 0.0, "rate_limit_burst": 0.0, "rate_limit_concurrency": 0.0},
			defaultRPS: 20, defaultBurst: 40, defaultConc: 20,
			wantRPS: 0, wantBurst: 0, wantConc: 0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rps, burst, conc := resolveTenantLimits(c.settings, c.defaultRPS, c.defaultBurst, c.defaultConc)
			if rps != c.wantRPS || burst != c.wantBurst || conc != c.wantConc {
				t.Fatalf("resolveTenantLimits(%v, %v, %v, %v) = (%v, %v, %v), want (%v, %v, %v)",
					c.settings, c.defaultRPS, c.defaultBurst, c.defaultConc,
					rps, burst, conc, c.wantRPS, c.wantBurst, c.wantConc)
			}
		})
	}
}
