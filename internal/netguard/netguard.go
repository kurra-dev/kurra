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

// ipClass sorts an address into what may ever reach it: ipSafe is
// ordinary public space, ipPrivate is internal space an operator can
// approve (RFC1918, ULA, CGNAT), ipHard is never a legitimate target.
type ipClass int

const (
	ipSafe ipClass = iota
	ipPrivate
	ipHard
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

var (
	cgnatNet = mustCIDR("100.64.0.0/10")

	// hardBlockedV4 are non-routable or special-purpose IPv4 ranges (the
	// Go net.IP predicates already cover loopback, link-local, multicast
	// and the unspecified address).
	hardBlockedV4 = []*net.IPNet{
		mustCIDR("0.0.0.0/8"),
		mustCIDR("192.0.0.0/24"),
		mustCIDR("192.0.2.0/24"),
		mustCIDR("198.18.0.0/15"),
		mustCIDR("198.51.100.0/24"),
		mustCIDR("203.0.113.0/24"),
		mustCIDR("240.0.0.0/4"),
	}

	// metadataAlibaba sits inside CGNAT, which is otherwise approvable.
	metadataAlibaba = net.IPv4(100, 100, 100, 200).To4()

	nat64WellKnown = mustCIDR("64:ff9b::/96")
	nat64LocalUse  = mustCIDR("64:ff9b:1::/48")
	sixToFourNet   = mustCIDR("2002::/16")
	teredoNet      = mustCIDR("2001::/32")
	v4CompatNet    = mustCIDR("::/96")
)

func inAny(nets []*net.IPNet, ip net.IP) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func maxClass(a, b ipClass) ipClass {
	if b > a {
		return b
	}
	return a
}

func classifyV4(ip net.IP) ipClass {
	switch {
	case ip.Equal(metadataAlibaba),
		ip.IsLoopback(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified(),
		inAny(hardBlockedV4, ip):
		return ipHard
	case ip.IsPrivate(), cgnatNet.Contains(ip):
		return ipPrivate
	}
	return ipSafe
}

func classifyIP(ip net.IP) ipClass {
	if v4 := ip.To4(); v4 != nil { // plain and IPv4-mapped
		return classifyV4(v4)
	}
	v6 := ip.To16()
	if v6 == nil {
		return ipHard
	}
	switch {
	case ip.IsLoopback(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified():
		return ipHard
	case v4CompatNet.Contains(v6), teredoNet.Contains(v6):
		// Deprecated IPv4-compatible and Teredo forms are never a
		// legitimate target.
		return ipHard
	case nat64WellKnown.Contains(v6):
		return classifyV4(v6[12:16])
	case nat64LocalUse.Contains(v6):
		// RFC 6052 /48 layout: the IPv4 address skips the reserved u octet.
		embedded := net.IP{v6[6], v6[7], v6[9], v6[10]}
		return maxClass(ipPrivate, classifyV4(embedded))
	case sixToFourNet.Contains(v6):
		return classifyV4(v6[2:6])
	case ip.IsPrivate(): // RFC4193 ULA
		return ipPrivate
	}
	return ipSafe
}

func isSafeIP(ip net.IP) bool { return classifyIP(ip) == ipSafe }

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
// 169.254.169.254 cloud-metadata range), unspecified, multicast,
// reserved/documentation/benchmarking space, the 100.100.100.200
// metadata address, and IPv6 forms (NAT64, 6to4, IPv4-mapped) wrapping
// any of those. RFC1918/ULA/CGNAT private ranges are deliberately not
// blocked here.
func IsHardBlockedIP(ip net.IP) bool {
	return classifyIP(ip) == ipHard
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
