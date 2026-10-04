package api

import (
	"context"

	"github.com/kurra-dev/kurra/internal/netguard"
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
// target for orgID. Every upstream a tenant can configure funnels through
// this before being persisted. In a self-signup multi-tenant SaaS the
// tenant configuring the value is not an automatically-trusted actor,
// so private ranges are rejected, not just loopback/link-local — see
// internal/netguard.IsSafeHost's doc for the full rationale and the
// fail-open-on-DNS-error behavior. orgID lets a licensed organization's
// own private-network allowlist (enterprise/netallowlist) except a
// specific prefix from that default block; orgID == "" behaves exactly
// like the unlicensed/OSS case.
func IsSafeUpstreamHost(ctx context.Context, orgID, host string) bool {
	return netguard.IsSafeHostForOrg(ctx, orgID, host)
}

// IsSafeUpstreamHostPort is IsSafeUpstreamHost for a "host" or
// "host:port" value.
func IsSafeUpstreamHostPort(ctx context.Context, orgID, hostport string) bool {
	return netguard.IsSafeHostPortForOrg(ctx, orgID, hostport)
}

// IsSafeUpstreamURL is IsSafeUpstreamHost for a full URL value.
func IsSafeUpstreamURL(ctx context.Context, orgID, raw string) bool {
	return netguard.IsSafeURLForOrg(ctx, orgID, raw)
}
