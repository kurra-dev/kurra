package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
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

// TenantRateLimit returns middleware enforcing a per-tenant RPS+burst and
// max-concurrency limit, keyed by PrincipalFrom(c).TenantID — it must run
// after whichever with*Auth middleware set the principal (see
// auth_middleware.go), the same ordering constraint RequireRole has. Most
// routes fit this shape; the two exceptions are terraform's archive routes,
// which authenticate off their own {enc} path value from inside the handler
// rather than a preceding with*Auth — see checkTenantRateLimit, which they
// call directly once they've set the principal themselves. Ecosystem-scoped:
// writes a plain-text 429 (writeRateLimited) — admin routes use
// AdminTenantRateLimit instead, which writes the APIError envelope.
func TenantRateLimit(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, release := checkTenantRateLimit(c, deps, PrincipalFrom(c).TenantID, writeRateLimited)
		if !ok {
			return
		}
		defer release()
		c.Next()
	}
}

// AdminTenantRateLimit is TenantRateLimit for the admin API only — see
// contributing/api.md §4. Never registered on an ecosystem route.
func AdminTenantRateLimit(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, release := checkTenantRateLimit(c, deps, PrincipalFrom(c).TenantID, writeRateLimitedJSON)
		if !ok {
			return
		}
		defer release()
		c.Next()
	}
}

// rateLimitWriter writes a 429 response once the Retry-After/X-RateLimit-*
// headers are already set — see writeRateLimited (ecosystem, plain text)
// and writeRateLimitedJSON (admin API, APIError envelope).
type rateLimitWriter func(c *gin.Context, retryAfter time.Duration, limit, remaining int)

// checkTenantRateLimit is TenantRateLimit's actual check, factored out so a
// handler that resolves its own tenant identity mid-handler (terraform's
// archive routes — see withTerraformArchivePrincipal) can enforce the same
// limit without going through gin middleware ordering. Writes a 429 (via
// onLimited) and aborts c on false. release is always non-nil; the caller
// must defer it whenever ok is true to free the concurrency slot — same
// contract as ConcurrencyLimiter.TryAcquire.
func checkTenantRateLimit(c *gin.Context, deps Deps, tenantID string, onLimited rateLimitWriter) (ok bool, release func()) {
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
		recordRateLimitRejection(c, deps, "rps")
		onLimited(c, retryAfter, burst, remaining)
		return false, func() {}
	}

	acquired, release := deps.RateLimitConcurrency.TryAcquire(tenantID, concurrency)
	if !acquired {
		recordRateLimitRejection(c, deps, "concurrency")
		onLimited(c, rateLimitConcurrencyRetryAfter, burst, 0)
		return false, func() {}
	}
	return true, release
}

// recordRateLimitRejection increments Deps.RateLimitRejections (label:
// reason — "rps" or "concurrency", a bounded 2-value set). Deliberately
// never tenant ID: a rejected request's tenant identity belongs on the
// request's trace span (see setPrincipal in auth_middleware.go), not an
// unbounded Prometheus label — see the architecture doc.
func recordRateLimitRejection(c *gin.Context, deps Deps, reason string) {
	if deps.RateLimitRejections == nil {
		return
	}
	deps.RateLimitRejections.Add(c.Request.Context(), 1, metric.WithAttributes(attribute.String("reason", reason)))
}

// rateLimitHeaders sets the informational Retry-After/X-RateLimit-*
// headers shared by both writers below. X-RateLimit-* over the newer
// no-prefix RateLimit-* draft, since it's the more widely recognized
// convention among client tooling.
func rateLimitHeaders(c *gin.Context, retryAfter time.Duration, limit, remaining int) {
	c.Header("Retry-After", strconv.Itoa(int(retryAfter.Round(time.Second).Seconds())))
	c.Header("X-RateLimit-Limit", strconv.Itoa(limit))
	c.Header("X-RateLimit-Remaining", strconv.Itoa(remaining))
}

// writeRateLimited writes a plain-text 429 — the ecosystem-scoped
// rateLimitWriter, used by every ecosystem route and (via
// checkTenantRateLimit's direct callers) terraform's archive routes.
func writeRateLimited(c *gin.Context, retryAfter time.Duration, limit, remaining int) {
	rateLimitHeaders(c, retryAfter, limit, remaining)
	c.String(http.StatusTooManyRequests, "rate limit exceeded")
	c.Abort()
}

// writeRateLimitedJSON writes the admin API's structured 429 — see
// contributing/api.md §4.
func writeRateLimitedJSON(c *gin.Context, retryAfter time.Duration, limit, remaining int) {
	rateLimitHeaders(c, retryAfter, limit, remaining)
	WriteError(c, http.StatusTooManyRequests, CodeRateLimited, "rate limit exceeded")
}
