package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/settings"
)

// rateLimitConcurrencyRetryAfter is the fixed Retry-After sent when a
// request is rejected for exceeding the concurrency limit rather than the
// RPS limit. Unlike the token-bucket dimension, there's no fixed schedule
// for when an in-flight slot frees up (it depends on when some other
// request finishes), so this is a floor, not a computed wait.
const rateLimitConcurrencyRetryAfter = time.Second

// resolveTenantLimits reads a tenant's rate-limit overrides out of an
// EffectiveSettings map:
//
//	settings["rate_limit_rps"]         float64
//	settings["rate_limit_burst"]       float64
//	settings["rate_limit_concurrency"] float64
//
// A missing key, or one of the wrong type, falls back to the corresponding
// default. A present, valid 0 is not "missing" — it fully overrides the
// default (0 disables that dimension), same as TokenBucket.Wait/Allow's
// rate<=0 convention.
func resolveTenantLimits(effective map[string]any, defaultRPS float64, defaultBurst, defaultConcurrency int) (rps float64, burst, concurrency int) {
	rps, burst, concurrency = defaultRPS, defaultBurst, defaultConcurrency
	if v, ok := settings.Number(effective, settings.KeyRateLimitRPS); ok {
		rps = v
	}
	if v, ok := settings.Number(effective, settings.KeyRateLimitBurst); ok {
		burst = int(v)
	}
	if v, ok := settings.Number(effective, settings.KeyRateLimitConcurrency); ok {
		concurrency = int(v)
	}
	return rps, burst, concurrency
}

// TenantRateLimit returns middleware enforcing a per-tenant RPS+burst and
// max-concurrency limit, keyed by PrincipalFrom(c).TenantID — it must run
// after whichever with*Auth middleware set the principal (see
// auth_middleware.go), the same ordering constraint RequirePermission has. Most
// routes fit this shape; the two exceptions are terraform's archive routes,
// which authenticate off their own {enc} path value from inside the handler
// rather than a preceding with*Auth — see checkTenantRateLimit, which they
// call directly once they've set the principal themselves. Ecosystem-scoped:
// writes a plain-text 429 (writeRateLimited) — admin routes use
// AdminTenantRateLimit instead, which writes the APIError envelope.
func TenantRateLimit(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, release := admitTenantRequest(c, deps, PrincipalFrom(c), writeRateLimited)
		if !ok {
			return
		}
		defer release.done()
		c.Next()
	}
}

// AdminTenantRateLimit is TenantRateLimit for the admin API only — see
// contributing/api.md §4. Never registered on an ecosystem route.
func AdminTenantRateLimit(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, release := admitTenantRequest(c, deps, PrincipalFrom(c), writeRateLimitedJSON)
		if !ok {
			return
		}
		defer release.done()
		c.Next()
	}
}

// inboundRelease gives an admitted request's place back once it has ended.
// An interface rather than a func, so a slot is one without a closure
// allocated for it.
type inboundRelease interface{ done() }

// releaseFunc is a release func as an inboundRelease.
type releaseFunc func()

func (f releaseFunc) done() { f() }

// noRelease is the release of a request that holds nothing.
var noRelease inboundRelease = releaseFunc(func() {})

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
//
// Takes the whole principal, not just TenantID, so it can resolve
// OrganizationID too: RateLimitTokensDistributed/RateLimitConcurrencyDistributed
// (non-nil only when enterprise + KURRA_VALKEY_ADDR is configured) are
// only used for an organization licensed for
// entitlement.FeatureDistributedRuntime — everyone else gets
// RateLimitTokens/RateLimitConcurrency, the always-present local
// default. See entitlement.FeatureDistributedRuntime's own doc for why
// this dispatch belongs here and not inside the Limiter/Concurrency
// implementations themselves.
func checkTenantRateLimit(c *gin.Context, deps Deps, principal auth.Principal, onLimited rateLimitWriter) (ok bool, release func()) {
	ok, r := admitTenantRequest(c, deps, principal, onLimited)
	return ok, r.done
}

// admitTenantRequest is checkTenantRateLimit, with the release as an
// inboundRelease, never nil.
func admitTenantRequest(c *gin.Context, deps Deps, principal auth.Principal, onLimited rateLimitWriter) (bool, inboundRelease) {
	tenantID := principal.TenantID
	rps, burst, concurrency := deps.RateLimitDefaultRPS, deps.RateLimitDefaultBurst, deps.RateLimitDefaultConcurrency
	if tenantID == "" {
		// An organization session: limited per organization, at the defaults.
		tenantID = "org:" + principal.OrganizationID
	} else if deps.Gateway != nil && deps.Gateway.Settings != nil {
		if settings, err := deps.Gateway.Settings.EffectiveSettings(c.Request.Context(), tenantID); err == nil {
			rps, burst, concurrency = resolveTenantLimits(settings, rps, burst, concurrency)
		}
		// A lookup error falls back to the defaults already assigned above
		// — same posture as fetchWithMode's Settings-lookup-failure
		// handling: a settings-store hiccup degrades to the safe default,
		// it doesn't fail the request.
	}

	tokens, tokenConcurrency := deps.RateLimitTokens, deps.RateLimitConcurrency
	if deps.RateLimitTokensDistributed != nil && deps.Entitlement != nil {
		if licensed, err := deps.Entitlement.HasFeature(c.Request.Context(), principal.OrganizationID, entitlement.FeatureDistributedRuntime); err == nil && licensed {
			tokens, tokenConcurrency = deps.RateLimitTokensDistributed, deps.RateLimitConcurrencyDistributed
		}
		// An entitlement-lookup error falls back to the local default
		// already assigned above — never fail the request over this.
	}

	if deps.RateLimitPrincipals == nil {
		if allowed, retryAfter, remaining := tokens.Allow(tenantID, rps, float64(burst)); !allowed {
			recordRateLimitRejection(c, deps, tenantID, rejectRPS)
			onLimited(c, retryAfter, burst, remaining)
			return false, noRelease
		}
		acquired, release := tokenConcurrency.TryAcquire(tenantID, concurrency)
		if !acquired {
			recordRateLimitRejection(c, deps, tenantID, rejectConcurrency)
			onLimited(c, rateLimitConcurrencyRetryAfter, burst, 0)
			return false, noRelease
		}
		return true, releaseFunc(release)
	}
	slot, refused := deps.RateLimitPrincipals.admit(tenantID, inboundPrincipal(c, principal), tokens, tokenConcurrency, rps, burst, concurrency)
	if refused != nil {
		recordRateLimitRejection(c, deps, tenantID, refused.reason)
		onLimited(c, refused.retryAfter, burst, refused.remaining)
		return false, noRelease
	}
	if slot == nil {
		return true, noRelease
	}
	// The slot is the request's context from here, so the fills it waits on
	// can park it.
	slot.Context = c.Request.Context()
	c.Request = c.Request.WithContext(slot)
	return true, slot
}

// writeParkRefused answers a request waiting on a fill that its tenant's or
// principal's parked cap refused, as the concurrency limit refuses one. It
// reports whether err was that refusal.
func writeParkRefused(c *gin.Context, deps Deps, err error) bool {
	var refused *inboundRefusal
	if !errors.As(err, &refused) {
		return false
	}
	recordRateLimitRejection(c, deps, refused.tenant, refused.reason)
	writeRateLimited(c, refused.retryAfter, refused.limit, refused.remaining)
	return true
}

// inboundPrincipal is who principal is to its tenant's shared limits. A
// principal that names nobody is its client's address, as the trusted proxies
// report it, which the request's context then carries for the limits further
// on.
func inboundPrincipal(c *gin.Context, principal auth.Principal) string {
	if principal.Actor() == "" {
		c.Request = c.Request.WithContext(auth.WithClientAddress(c.Request.Context(), c.ClientIP()))
	}
	return auth.PrincipalKey(c.Request.Context(), principal)
}

// recordRateLimitRejection increments Deps.RateLimitRejections (labels:
// tenant_id, and reason: "rps" and "concurrency" for the tenant's own limits,
// "principal_rps" and "principal_concurrency" for a principal held to its
// share of them, and "queue_full" for a request waiting on a fill beyond the
// tenant's or principal's parked cap). Never by principal.
func recordRateLimitRejection(c *gin.Context, deps Deps, tenantID, reason string) {
	if deps.RateLimitRejections == nil {
		return
	}
	deps.RateLimitRejections.Add(c.Request.Context(), 1, metric.WithAttributes(
		attribute.String("tenant_id", tenantID), attribute.String("reason", reason)))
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
