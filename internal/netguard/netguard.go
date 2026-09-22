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
