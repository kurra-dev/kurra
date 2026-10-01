// Package netguard is a small, dependency-free SSRF guard: is a given
// hostname/URL safe to let kurra's own process fetch, given that the
// value naming it may have been supplied by a tenant (or, transitively,
// by a real upstream registry's own 401 challenge — see
// internal/registry/oci's exchangeBearerToken) rather than an
// operator. Kept dependency-free (no internal/api, no internal/tenancy)
// specifically so both internal/api (config-time validation of a
// tenant-configured upstream) and internal/registry/oci (request-time
// validation of an upstream-supplied WWW-Authenticate realm) can import
// it without an import cycle — internal/api already imports
// internal/registry/oci to construct adapters.
package netguard

import (
	"context"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
)

// allowPrivate is set once at startup — off by default, the secure
// posture for a real (especially multi-tenant SaaS) deployment. Local
// dev/functional-test tooling that deliberately points a tenant upstream
// at a loopback-adjacent address sets it to opt back in.
var allowPrivate atomic.Bool

// SetAllowPrivate overrides IsSafeHost's default deny posture for
// loopback/link-local/private/unspecified/multicast targets. Call once
// at startup.
func SetAllowPrivate(allow bool) {
	allowPrivate.Store(allow)
}

// unsafeHostnames are literal hostnames rejected before any DNS
// resolution is even attempted — host.docker.internal in particular only
// resolves inside a container runtime, which may or may not be the same
// environment this check runs in.
var unsafeHostnames = map[string]bool{
	"localhost":            true,
	"host.docker.internal": true,
}

// IsSafeHost reports whether host (a bare hostname or literal IP, no
// port) is safe to use as an outbound fetch target. Resolves host via
// DNS and rejects it if *any* resolved address is
// loopback/link-local/private/unspecified/multicast — private ranges
// included, since a real deployment's own infrastructure typically
// lives on RFC1918 addressing inside its own VPC. Fails open (returns
// true) when DNS resolution itself errors: nothing resolves yet, so
// nothing to protect against yet either — every literal-IP attack is
// already caught by the ParseIP branch below without needing a lookup
// at all, and a hostname that starts resolving to something unsafe only
// later is a DNS-rebinding concern a request-time re-check (which is
// exactly what calling this from exchangeBearerToken, not just
// config-time validation, closes) has to catch on its own next call.
func IsSafeHost(host string) bool {
	if allowPrivate.Load() {
		return true
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || unsafeHostnames[host] {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return isSafeIP(ip)
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if !isSafeIP(ip) {
			return false
		}
	}
	return true
}

func isSafeIP(ip net.IP) bool {
	return !ip.IsLoopback() &&
		!ip.IsPrivate() && // RFC1918 (IPv4) and RFC4193 ULA (IPv6)
		!ip.IsLinkLocalUnicast() && // includes the 169.254.169.254 cloud metadata range
		!ip.IsLinkLocalMulticast() &&
		!ip.IsInterfaceLocalMulticast() &&
		!ip.IsMulticast() &&
		!ip.IsUnspecified()
}

// IsSafeHostPort is IsSafeHost for a "host" or "host:port" value.
func IsSafeHostPort(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		// No port present: SplitHostPort errors on a bare host.
		host = hostport
	}
	return IsSafeHost(host)
}

// IsSafeURL is IsSafeHost for a full URL value.
func IsSafeURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return IsSafeHost(u.Hostname())
}

// PrivateNetworkAllowlistResolver resolves whether host is covered by
// orgID's organization-configured exception to the default private-
// network SSRF block — an enterprise-only capability
// (enterprise/netallowlist). Structural, like cache.BlocklistChecker and
// api.UpstreamAccessChecker: no import of internal/entitlement or
// internal/tenancy needed here, the enterprise implementation just
// type-asserts against this shape. See
// the private network allowlist design.
type PrivateNetworkAllowlistResolver interface {
	IsAllowed(ctx context.Context, orgID, host string) (bool, error)
}

// allowlistResolver is nil (the OSS default, and any deployment without
// the feature licensed/wired) until SetPrivateNetworkAllowlistResolver
// is called once at startup — same single-package-level-knob shape as
// allowPrivate above.
var allowlistResolver atomic.Pointer[PrivateNetworkAllowlistResolver]

// SetPrivateNetworkAllowlistResolver registers the enterprise resolver
// consulted by IsSafeHostForOrg/IsSafeHostContext. Call once at startup
// (cmd/kurra's registerEnterpriseFeatures-equivalent wiring); nil clears
// it back to "no bypass possible," the OSS-equivalent default.
func SetPrivateNetworkAllowlistResolver(r PrivateNetworkAllowlistResolver) {
	if r == nil {
		allowlistResolver.Store(nil)
		return
	}
	allowlistResolver.Store(&r)
}

// IsSafeHostForOrg is IsSafeHost, additionally permitting a host that
// fails IsSafeHost when orgID has a matching entry in that organization's
// configured private-network allowlist. orgID == "" (no principal/org
// context available at this call site) or no resolver registered (OSS,
// or a self-hosted deployment that hasn't licensed the feature) behaves
// exactly like IsSafeHost — there is no way to get a bypass without both
// an org and a registered, licensed resolver.
//
// Fails CLOSED on a resolver error — the opposite of IsSafeHost's own
// fail-open-on-DNS-error posture. A DNS lookup failing means nothing
// resolves yet, so there's nothing to protect against yet either; an
// allowlist lookup failing means kurra couldn't determine whether a
// bypass is authorized, and silently granting one anyway would turn a
// transient DB error into an SSRF hole.
func IsSafeHostForOrg(ctx context.Context, orgID, host string) bool {
	if IsSafeHost(host) {
		return true
	}
	if orgID == "" {
		return false
	}
	rp := allowlistResolver.Load()
	if rp == nil {
		return false
	}
	allowed, err := (*rp).IsAllowed(ctx, orgID, host)
	if err != nil {
		return false
	}
	return allowed
}

// IsSafeHostPortForOrg is IsSafeHostForOrg for a "host" or "host:port"
// value.
func IsSafeHostPortForOrg(ctx context.Context, orgID, hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	return IsSafeHostForOrg(ctx, orgID, host)
}

// IsSafeURLForOrg is IsSafeHostForOrg for a full URL value.
func IsSafeURLForOrg(ctx context.Context, orgID, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return IsSafeHostForOrg(ctx, orgID, u.Hostname())
}

// orgIDContextKey is unexported so only ContextWithOrgID can set it and
// only OrgIDFromContext can read it back.
type orgIDContextKey struct{}

// ContextWithOrgID attaches orgID to ctx for IsSafeHostContext to read
// back later. Exists for call sites whose signature is fixed by a third
// party and can't take an explicit orgID parameter —
// net/http.Transport.DialContext and http.Client.CheckRedirect
// (internal/registry/transport.go) are the two that matter here: they
// run on a single shared *http.Client reused across every tenant and
// every ecosystem adapter, so ctx is the only per-request channel
// available to them. cache.Gateway's Fetch*/FetchMetadataLive methods
// tag ctx with the calling principal's OrganizationID right before
// invoking the adapter — every other call site (registry/oci's
// exchangeBearerToken, enterprise/sso's OIDC discovery, and every
// config-time write-path validator) already has an explicit orgID in
// scope and should call IsSafeHostForOrg directly instead.
func ContextWithOrgID(ctx context.Context, orgID string) context.Context {
	if orgID == "" {
		return ctx
	}
	return context.WithValue(ctx, orgIDContextKey{}, orgID)
}

// OrgIDFromContext returns whatever orgID ContextWithOrgID attached to
// ctx, or "" if none.
func OrgIDFromContext(ctx context.Context) string {
	orgID, _ := ctx.Value(orgIDContextKey{}).(string)
	return orgID
}

// IsSafeHostContext is IsSafeHostForOrg using whatever org ID
// ContextWithOrgID attached to ctx — see its doc for why this
// indirection exists instead of every caller passing orgID explicitly.
func IsSafeHostContext(ctx context.Context, host string) bool {
	return IsSafeHostForOrg(ctx, OrgIDFromContext(ctx), host)
}

// IsHardBlockedIP reports whether ip is never a legitimate outbound
// target even when private addressing is approved (a bucket's
// AllowPrivateEndpoint): loopback, link-local (including the
// 169.254.169.254 cloud-metadata range), unspecified and multicast.
// RFC1918/ULA private ranges are deliberately not blocked here.
func IsHardBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

// IsPrivateApprovableHost reports whether host (bare hostname or IP) may
// be approved as a private endpoint: every address it resolves to must
// clear IsHardBlockedIP, and "localhost" is refused by name. Like
// IsSafeHost it fails open when DNS doesn't resolve yet; the dial-time
// check in registry.NewPrivateAwareHTTPClient is what actually enforces.
func IsPrivateApprovableHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || host == "localhost" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !IsHardBlockedIP(ip)
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return true
	}
	for _, ip := range ips {
		if IsHardBlockedIP(ip) {
			return false
		}
	}
	return true
}
