package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// rateLimitConcurrencyRetryAfter is the fixed Retry-After sent when a
// request is rejected for exceeding the concurrency limit rather than the
// RPS limit. Unlike the token-bucket dimension, there's no fixed schedule
// for when an in-flight slot frees up (it depends on when some other
// request finishes), so this is a floor, not a computed wait.
const rateLimitConcurrencyRetryAfter = time.Second

// resolveTenantLimits reads a tenant's rate-limit overrides out of an
// EffectiveSettings map (mirrors cache.ResolveFetchMode's pattern,
// internal/cache/fetchmode.go):
//
//	settings["rate_limit_rps"]         float64
//	settings["rate_limit_burst"]       float64
//	settings["rate_limit_concurrency"] float64
//
// A missing key, or one of the wrong type, falls back to the corresponding
// default. A present, valid 0 is not "missing" — it fully overrides the
// default (0 disables that dimension), same as TokenBucket.Wait/Allow's
// rate<=0 convention.
func resolveTenantLimits(settings map[string]any, defaultRPS float64, defaultBurst, defaultConcurrency int) (rps float64, burst, concurrency int) {
	rps, burst, concurrency = defaultRPS, defaultBurst, defaultConcurrency
	if v, ok := settings["rate_limit_rps"].(float64); ok {
		rps = v
	}
	if v, ok := settings["rate_limit_burst"].(float64); ok {
		burst = int(v)
	}
	if v, ok := settings["rate_limit_concurrency"].(float64); ok {
		concurrency = int(v)
	}
	return rps, burst, concurrency
}

// tenantRateLimit returns middleware enforcing a per-tenant RPS+burst and
// max-concurrency limit, keyed by principalFrom(c).TenantID — it must run
// after whichever with*Auth middleware set the principal (see
// auth_middleware.go), the same ordering constraint requireRole has. Most
// routes fit this shape; the two exceptions are terraform's archive routes,
// which authenticate off their own {enc} path value from inside the handler
// rather than a preceding with*Auth — see checkTenantRateLimit, which they
// call directly once they've set the principal themselves.
func tenantRateLimit(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, release := checkTenantRateLimit(c, deps, principalFrom(c).TenantID)
		if !ok {
			return
		}
		defer release()
		c.Next()
	}
}

// checkTenantRateLimit is tenantRateLimit's actual check, factored out so a
// handler that resolves its own tenant identity mid-handler (terraform's
// archive routes — see withTerraformArchivePrincipal) can enforce the same
// limit without going through gin middleware ordering. Writes a 429 and
// aborts c on false. release is always non-nil; the caller must defer it
// whenever ok is true to free the concurrency slot — same contract as
// ConcurrencyLimiter.TryAcquire.
func checkTenantRateLimit(c *gin.Context, deps Deps, tenantID string) (ok bool, release func()) {
	rps, burst, concurrency := deps.RateLimitDefaultRPS, deps.RateLimitDefaultBurst, deps.RateLimitDefaultConcurrency
	if deps.Gateway != nil && deps.Gateway.Settings != nil {
		if settings, err := deps.Gateway.Settings.EffectiveSettings(c.Request.Context(), tenantID); err == nil {
			rps, burst, concurrency = resolveTenantLimits(settings, rps, burst, concurrency)
		}
		// A lookup error falls back to the defaults already assigned above
		// — same posture as fetchWithMode's Settings-lookup-failure
		// handling: a settings-store hiccup degrades to the safe default,
		// it doesn't fail the request.
	}

	if allowed, retryAfter, remaining := deps.RateLimitTokens.Allow(tenantID, rps, float64(burst)); !allowed {
		writeRateLimited(c, retryAfter, burst, remaining)
		return false, func() {}
	}

	acquired, release := deps.RateLimitConcurrency.TryAcquire(tenantID, concurrency)
	if !acquired {
		writeRateLimited(c, rateLimitConcurrencyRetryAfter, burst, 0)
		return false, func() {}
	}
	return true, release
}

// writeRateLimited writes a 429 with Retry-After and the informational
// X-RateLimit-Limit/-Remaining headers, then aborts the chain. No shared
// JSON error-response helper exists anywhere in this package — this
// follows the repo's existing plain-text-error convention (c.String).
// No 429/Retry-After precedent existed in cachegate before this; this is
// what sets it — X-RateLimit-* over the newer no-prefix RateLimit-* draft,
// since it's the more widely recognized convention among client tooling.
func writeRateLimited(c *gin.Context, retryAfter time.Duration, limit, remaining int) {
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Round(time.Second).Seconds())))
	c.Header("X-RateLimit-Limit", strconv.Itoa(limit))
	c.Header("X-RateLimit-Remaining", strconv.Itoa(remaining))
	c.String(http.StatusTooManyRequests, "rate limit exceeded")
	c.Abort()
}
