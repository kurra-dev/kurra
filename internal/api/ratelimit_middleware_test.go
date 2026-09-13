package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// newRejectionCounter builds a real Int64Counter over a ManualReader, so a
// test can assert on what checkTenantRateLimit actually recorded.
func newRejectionCounter(t *testing.T) (metric.Int64Counter, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	counter, err := mp.Meter("test").Int64Counter("ratelimit.rejections")
	if err != nil {
		t.Fatalf("Int64Counter: %v", err)
	}
	return counter, reader
}

// rejectionReasons collects the "reason" attribute of every recorded data
// point for the ratelimit.rejections counter.
func rejectionReasons(t *testing.T, reader *sdkmetric.ManualReader) []string {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var reasons []string
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "ratelimit.rejections" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("ratelimit.rejections is not a Sum[int64]: %T", m.Data)
			}
			for _, dp := range sum.DataPoints {
				for i := int64(0); i < dp.Value; i++ {
					if v, ok := dp.Attributes.Value(attribute.Key("reason")); ok {
						reasons = append(reasons, v.AsString())
					}
				}
			}
		}
	}
	return reasons
}

// newRateLimitTestRouter builds a minimal engine mirroring the real
// with*Auth -> TenantRateLimit -> handler chain router.go wires up, so
// TenantRateLimit is exercised through a real gin dispatch rather than
// called directly.
func newRateLimitTestRouter(deps Deps, principal auth.Principal) *gin.Engine {
	engine := gin.New()
	engine.GET("/test",
		func(c *gin.Context) { c.Set(principalContextKey, principal) }, // stand-in for a with*Auth middleware
		TenantRateLimit(deps),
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
	counter, reader := newRejectionCounter(t)
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
		RateLimitRejections:         counter,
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

	if reasons := rejectionReasons(t, reader); len(reasons) != 1 || reasons[0] != "rps" {
		t.Fatalf("rejection reasons = %v, want [\"rps\"]", reasons)
	}
}

func TestTenantRateLimit_RejectsOverConcurrency_429(t *testing.T) {
	counter, reader := newRejectionCounter(t)
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 1,
		RateLimitRejections:         counter,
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

	if reasons := rejectionReasons(t, reader); len(reasons) != 1 || reasons[0] != "concurrency" {
		t.Fatalf("rejection reasons = %v, want [\"concurrency\"]", reasons)
	}
}

// TestTenantRateLimit_RejectionCounterNilIsSafe covers the zero-value Deps
// every other test in this file already exercises (RateLimitRejections
// left nil) — recordRateLimitRejection must not panic when metrics are
// disabled.
func TestTenantRateLimit_RejectionCounterNilIsSafe(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1"})

	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil)) // would panic here if unsafe
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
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

// --- entitlement.FeatureDistributedRuntime dispatch ---------------------
//
// These use a real ratelimit.TokenBucket as the "distributed" backend,
// pre-exhausted for t1's burst up front — a licensed org's very first
// request should already see it as rate-limited if (and only if)
// checkTenantRateLimit actually dispatched to it instead of the fresh
// local backend. This exercises the real Allow/TryAcquire behavior
// rather than a call-counting spy.

func TestTenantRateLimit_LicensedOrgUsesDistributedBackend(t *testing.T) {
	local := ratelimit.NewTokenBucket()
	distributed := ratelimit.NewTokenBucket()
	distributed.Allow("t1", 100, 1) // consumes t1's only token up front

	deps := Deps{
		RateLimitTokens:             local,
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitTokensDistributed:  distributed,
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
		Entitlement:                 &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureDistributedRuntime: true}},
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1", OrganizationID: "org-licensed"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 — a licensed org should be checked against the pre-exhausted distributed backend, not the fresh local one", rec.Code)
	}
}

func TestTenantRateLimit_UnlicensedOrgUsesLocalBackend(t *testing.T) {
	local := ratelimit.NewTokenBucket()
	distributed := ratelimit.NewTokenBucket()
	distributed.Allow("t1", 100, 1) // pre-exhausted — must NOT be consulted

	deps := Deps{
		RateLimitTokens:             local,
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitTokensDistributed:  distributed,
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
		Entitlement:                 &fakeEntitlementChecker{}, // every feature false
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1", OrganizationID: "org-unlicensed"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 — an unlicensed org must fall back to the fresh local backend, never the distributed one", rec.Code)
	}
}

func TestTenantRateLimit_EntitlementLookupErrorFallsBackToLocal(t *testing.T) {
	local := ratelimit.NewTokenBucket()
	distributed := ratelimit.NewTokenBucket()
	distributed.Allow("t1", 100, 1) // pre-exhausted — must NOT be consulted

	deps := Deps{
		RateLimitTokens:             local,
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitTokensDistributed:  distributed,
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       1,
		RateLimitDefaultConcurrency: 10,
		Entitlement:                 &fakeEntitlementChecker{err: errors.New("entitlement store unavailable")},
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1", OrganizationID: "org1"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 — an entitlement lookup error must fall back to the local backend, never fail the request", rec.Code)
	}
}

// TestTenantRateLimit_NoDistributedBackendConfigured confirms a
// deployment with no Valkey configured (RateLimitTokensDistributed nil)
// behaves exactly as it did before this dispatch existed, regardless of
// what Entitlement reports.
func TestTenantRateLimit_NoDistributedBackendConfigured(t *testing.T) {
	deps := Deps{
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         100,
		RateLimitDefaultBurst:       100,
		RateLimitDefaultConcurrency: 10,
		Entitlement:                 &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureDistributedRuntime: true}},
	}
	engine := newRateLimitTestRouter(deps, auth.Principal{TenantID: "t1", OrganizationID: "org-licensed"})

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
