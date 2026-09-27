package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// SetAllowPrivateUpstreams overrides IsSafeUpstreamHost's default deny
// posture for loopback/link-local/private/unspecified/multicast
// targets. Call once at startup — see internal/netguard's package doc
// for why the actual logic lives there, not here.
func SetAllowPrivateUpstreams(allow bool) {
	netguard.SetAllowPrivate(allow)
}

// IsSafeUpstreamHost reports whether host (a bare hostname or literal
// IP, no port) is safe to use as a tenant-configured outbound fetch
// target for orgID. Every per-ecosystem upstream a tenant can configure —
// internal/upstream's OCI upstream_host, internal/aptupstream's
// upstream_base, npm's per-tenant settings override — funnels through
// this before being persisted. In a self-signup multi-tenant SaaS the
// tenant configuring the value is not an automatically-trusted actor,
// so private ranges are rejected, not just loopback/link-local — see
// internal/netguard.IsSafeHost's doc for the full rationale and the
// fail-open-on-DNS-error behavior. orgID lets a licensed organization's
// own private-network allowlist (enterprise/netallowlist) except a
// specific prefix from that default block — see
// the private network allowlist design; orgID == "" behaves exactly
// like the unlicensed/OSS case.
func IsSafeUpstreamHost(ctx context.Context, orgID, host string) bool {
	return netguard.IsSafeHostForOrg(ctx, orgID, host)
}

// IsSafeUpstreamHostPort is IsSafeUpstreamHost for a "host" or
// "host:port" value — internal/upstream's upstream_host shape.
func IsSafeUpstreamHostPort(ctx context.Context, orgID, hostport string) bool {
	return netguard.IsSafeHostPortForOrg(ctx, orgID, hostport)
}

// IsSafeUpstreamURL is IsSafeUpstreamHost for a full URL value —
// apt's upstream_base, npm's npm_upstream_url setting.
func IsSafeUpstreamURL(ctx context.Context, orgID, raw string) bool {
	return netguard.IsSafeURLForOrg(ctx, orgID, raw)
}

// validateUpstreamOverrideSettings checks any settings key this codebase
// treats as a tenant/org-configurable outbound fetch target (today,
// just npm's — tenancy.NpmUpstreamSettingsKey) against IsSafeUpstreamURL
// before it's persisted, writing a 422 and returning false if unsafe.
// settings is otherwise an unvalidated map[string]any by design (see
// the architecture doc's "New settings key" pattern) — this is a
// deliberate, narrow exception for the one key known to reach an
// outbound fetch. Shared by putTenantSettingsHandler and
// putOrgSettingsHandler: tenancy.EffectiveSettings resolves either
// level the same way, and an org-level override is exactly as capable
// of pointing kurra's own fetch at an internal address as a
// tenant-level one is.
func validateUpstreamOverrideSettings(c *gin.Context, orgID string, settings map[string]any) bool {
	raw, ok := settings[tenancy.NpmUpstreamSettingsKey]
	if !ok {
		return true
	}
	urlStr, isString := raw.(string)
	if !isString || urlStr == "" {
		// Not a string, or explicitly clearing the override —
		// resolveNpmAdapter's own type assertion/empty check already
		// treats either as "no override, use the default."
		return true
	}
	if !IsSafeUpstreamURL(c.Request.Context(), orgID, urlStr) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError,
			tenancy.NpmUpstreamSettingsKey+" must be a public, resolvable host — not loopback, link-local, or a private address",
			FieldError{Field: tenancy.NpmUpstreamSettingsKey, Message: "must not resolve to a loopback/link-local/private address"})
		return false
	}
	return true
}
