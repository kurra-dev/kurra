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

// admits reports whether the current settings let class be reached with no
// organization exception: public space always, private and hard-blocked
// space only under the allow-private switch, and a cloud control-plane
// address never.
func admits(class ipClass) bool {
	if allowPrivate.Load() {
		return class < ipMetadata
	}
	return class == ipSafe
}

// IsSafeHost reports whether host (a bare hostname or literal IP, no
// port) is safe to use as an outbound fetch target. Resolves host via
// DNS and rejects it if *any* resolved address is
// loopback/link-local/private/unspecified/multicast — private ranges
// included, since a real deployment's own infrastructure typically
// lives on RFC1918 addressing inside its own VPC. Fails open (returns
// true) when DNS resolution itself errors: nothing resolves yet, so
// nothing to protect against yet either — every literal-IP attack is
// already caught without needing a lookup at all, and a hostname that
// starts resolving to something unsafe only later is a DNS-rebinding
// concern a request-time re-check (which is exactly what calling this
// from exchangeBearerToken, not just config-time validation, closes) has
// to catch on its own next call. The allow-private switch admits private
// and loopback space, never a cloud control-plane address.
func IsSafeHost(host string) bool {
	return admits(hostClass(host))
}

// ipClass sorts an address into what may ever reach it: ipSafe is
// ordinary public space, ipPrivate is internal space an operator can
// approve (RFC1918, ULA, CGNAT), ipHard is never a legitimate target,
// and ipMetadata is a cloud control-plane address that no setting
// (allow-private switch, organization allowlist, private bucket endpoint)
// can reach.
type ipClass int

const (
	ipSafe ipClass = iota
	ipPrivate
	ipHard
	ipMetadata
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

	// metadataNets are cloud control-plane addresses: instance metadata,
	// credential endpoints and the host agents' DNS/time services.
	metadataNets = []*net.IPNet{
		mustCIDR("169.254.0.0/16"),     // link-local: IMDS, ECS/EKS credentials, VPC DNS and time
		mustCIDR("100.100.100.200/32"), // Alibaba, inside CGNAT
		mustCIDR("168.63.129.16/32"),   // Azure WireServer, host agent, DNS
		mustCIDR("192.0.0.192/32"),     // Oracle Cloud classic
		mustCIDR("fd00:ec2::/32"),      // AWS over IPv6
		mustCIDR("fd20:ce::254/128"),   // GCE over IPv6
	}

	nat64WellKnown    = mustCIDR("64:ff9b::/96")
	nat64LocalUse     = mustCIDR("64:ff9b:1::/48")
	sixToFourNet      = mustCIDR("2002::/16")
	teredoNet         = mustCIDR("2001::/32")
	v4CompatNet       = mustCIDR("::/96")
	ipv4TranslatedNet = mustCIDR("::ffff:0:0:0/96") // RFC 6145: ::ffff:0:a.b.c.d

	// hardBlockedV6 are documentation, discard and deprecated site-local
	// ranges.
	hardBlockedV6 = []*net.IPNet{
		mustCIDR("2001:db8::/32"),
		mustCIDR("3fff::/20"),
		mustCIDR("100::/64"),
		mustCIDR("fec0::/10"),
	}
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
	case inAny(metadataNets, ip):
		return ipMetadata
	case ip.IsLoopback(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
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
	case inAny(metadataNets, v6):
		return ipMetadata
	case ip.IsLoopback(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified():
		return ipHard
	case v4CompatNet.Contains(v6):
		// Deprecated IPv4-compatible form: never a target, and never a way
		// to name a control-plane address.
		return maxClass(ipHard, classifyV4(v6[12:16]))
	case teredoNet.Contains(v6):
		return ipHard
	case nat64WellKnown.Contains(v6), ipv4TranslatedNet.Contains(v6):
		return classifyV4(v6[12:16])
	case nat64LocalUse.Contains(v6):
		// RFC 6052 /48 layout: the IPv4 address skips the reserved u octet.
		embedded := net.IP{v6[6], v6[7], v6[9], v6[10]}
		return maxClass(ipPrivate, classifyV4(embedded))
	case sixToFourNet.Contains(v6):
		return classifyV4(v6[2:6])
	case inAny(hardBlockedV6, v6):
		return ipHard
	case ip.IsPrivate(): // RFC4193 ULA
		return ipPrivate
	}
	return ipSafe
}

func isSafeIP(ip net.IP) bool { return classifyIP(ip) == ipSafe }

// normHost lower-cases a host and strips brackets and every trailing dot.
func normHost(host string) string {
	return strings.TrimRight(strings.Trim(strings.ToLower(host), "[]"), ".")
}

// isMetadataHostname matches fully-qualified cloud metadata names only. A
// bare "metadata" is an ordinary cluster service name; if it really is the
// cloud service, the dial-time address check refuses it.
func isMetadataHostname(h string) bool {
	switch h {
	case "metadata.goog", "metadata.tencentyun.com":
		return true
	}
	for _, s := range []string{"metadata.google.internal", "instance-data.ec2.internal"} {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	// instance-data.<region>.compute.internal
	return strings.HasPrefix(h, "instance-data.") && strings.HasSuffix(h, ".compute.internal")
}

// isLocalHostname matches names that always mean the local host or its
// container runtime. They resolve only inside such a runtime, which may or
// may not be where this check runs, so they are refused before DNS.
func isLocalHostname(h string) bool {
	switch h {
	case "localhost", "host.docker.internal", "gateway.docker.internal", "kubernetes.docker.internal":
		return true
	}
	return strings.HasSuffix(h, ".localhost")
}

// nameClass classifies an already-normalised host by name alone.
func nameClass(h string) ipClass {
	switch {
	case h == "":
		return ipHard
	case isMetadataHostname(h):
		return ipMetadata
	case isLocalHostname(h):
		return ipHard
	}
	return ipSafe
}

// looksNumeric reports whether every dot-separated label is decimal (or
// octal) digits or 0x-prefixed hex digits: 2130706433, 0x7f.1, 0177.0.0.1,
// 127.1. Resolvers disagree on what these mean and no real host name is
// made of numbers alone.
func looksNumeric(h string) bool {
	for _, label := range strings.Split(h, ".") {
		if label == "" {
			return false
		}
		digits, hex := label, false
		if strings.HasPrefix(label, "0x") {
			digits, hex = label[2:], true
			if digits == "" {
				return false
			}
		}
		for _, r := range digits {
			switch {
			case r >= '0' && r <= '9':
			case hex && (r >= 'a' && r <= 'f'):
			default:
				return false
			}
		}
	}
	return true
}

// addrClass is the most restrictive class of a literal address, a
// numeric-looking name, or any address a name resolves to. A name that
// does not resolve yet is ipSafe: the dial validates the address it
// actually connects to.
func addrClass(h string) ipClass {
	if ip := net.ParseIP(h); ip != nil {
		return classifyIP(ip)
	}
	if looksNumeric(h) {
		return ipHard
	}
	ips, err := net.LookupIP(h)
	if err != nil {
		return ipSafe
	}
	class := ipSafe
	for _, ip := range ips {
		class = maxClass(class, classifyIP(ip))
	}
	return class
}

// hostClass is the most restrictive class of host: a name that is refused
// outright, a literal address, a numeric-looking name, or any address the
// name resolves to.
func hostClass(host string) ipClass {
	h := normHost(host)
	if c := nameClass(h); c != ipSafe {
		return c
	}
	return addrClass(h)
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
// network SSRF block (internal/netallowlist implements it). Structural, so
// this package imports neither internal/tenancy nor the implementation.
type PrivateNetworkAllowlistResolver interface {
	IsAllowed(ctx context.Context, orgID, host string) (bool, error)
}

// allowlistResolver is nil until SetPrivateNetworkAllowlistResolver is called
// once at startup — same single-package-level-knob shape as allowPrivate
// above.
var allowlistResolver atomic.Pointer[PrivateNetworkAllowlistResolver]

// SetPrivateNetworkAllowlistResolver registers the resolver consulted by
// IsSafeHostForOrg/IsSafeHostContext. Call once at startup; nil clears it
// back to "no bypass possible".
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
	class := hostClass(host)
	if admits(class) {
		return true
	}
	// An allowlist can never approve a cloud control-plane address or name,
	// so the resolver is not even consulted for one.
	if class == ipMetadata || orgID == "" {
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
	return classifyIP(ip) >= ipHard
}

// IsLocalHostIP reports whether ip, in any spelling (plain, IPv4-mapped,
// translated, NAT64, 6to4), is a loopback or unspecified address, which
// connects to the local host.
func IsLocalHostIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	if ip.To4() != nil {
		return false
	}
	v6 := ip.To16()
	if v6 == nil {
		return false
	}
	var embedded net.IP
	switch {
	case v4CompatNet.Contains(v6), nat64WellKnown.Contains(v6), ipv4TranslatedNet.Contains(v6):
		embedded = v6[12:16]
	case nat64LocalUse.Contains(v6):
		embedded = net.IP{v6[6], v6[7], v6[9], v6[10]}
	case sixToFourNet.Contains(v6):
		embedded = v6[2:6]
	default:
		return false
	}
	return embedded.IsLoopback() || embedded.IsUnspecified()
}

// IsCloudMetadataIP reports whether ip, in any spelling (plain,
// IPv4-mapped, translated, NAT64, 6to4), is a cloud control-plane address
// that no setting may ever reach.
func IsCloudMetadataIP(ip net.IP) bool {
	return classifyIP(ip) == ipMetadata
}

// OverlapsCloudMetadata reports whether n and a cloud control-plane range
// share any address (same address family only).
func OverlapsCloudMetadata(n *net.IPNet) bool {
	for _, m := range metadataNets {
		if n.Contains(m.IP) || m.Contains(n.IP) {
			return true
		}
	}
	return false
}

// IsBlockedHostname reports whether name is refused by name alone under
// the current settings: metadata names always, local aliases unless the
// allow-private switch admits them.
func IsBlockedHostname(name string) bool {
	return !admits(nameClass(normHost(name)))
}

// IsCloudMetadataHostname reports whether name is a cloud metadata service
// name, which no setting may ever reach.
func IsCloudMetadataHostname(name string) bool {
	return isMetadataHostname(normHost(name))
}

// IsNeverAllowlistableHostname reports whether no setting may ever approve
// name: a cloud metadata name or a local alias. Independent of the
// allow-private switch.
func IsNeverAllowlistableHostname(name string) bool {
	return nameClass(normHost(name)) >= ipHard
}

// IsPrivateApprovableHost reports whether host (bare hostname or IP) may
// be approved as a private endpoint: every address it resolves to must
// clear IsHardBlockedIP, and "localhost", "*.localhost" and metadata names
// are refused by name. Like IsSafeHost it fails open when DNS doesn't
// resolve yet; the dial-time check in registry.NewPrivateAwareHTTPClient
// is what actually enforces.
func IsPrivateApprovableHost(host string) bool {
	h := normHost(host)
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || isMetadataHostname(h) {
		return false
	}
	return addrClass(h) < ipHard
}
