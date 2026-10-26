// Package hostlistener serves hostname-addressed registries (Docker/OCI,
// Helm OCI, Terraform) on a listener of their own: the request's Host is
// resolved to a registry, which is handed to the handler registered for its
// ecosystem.
package hostlistener

import (
	"net"
	"strings"

	"github.com/kurra-dev/kurra/internal/registries"
)

// maxHostLength is the longest a DNS name can be.
const maxHostLength = 253

// NormalizeHost turns a Host header value into the hostname a registry is
// looked up by: any port is dropped, case and one trailing dot are ignored.
// IP literals and anything that cannot be a DNS name are rejected, so junk
// never reaches the resolver.
func NormalizeHost(host string) (string, bool) {
	host, ok := stripPort(host)
	if !ok {
		return "", false
	}
	host = registries.NormalizeHostname(host)
	if host == "" || len(host) > maxHostLength || net.ParseIP(host) != nil {
		return "", false
	}
	for _, label := range strings.Split(host, ".") {
		if registries.ValidateSlug(label) != nil {
			return "", false
		}
	}
	return host, true
}

// stripPort drops a numeric ":port" suffix. Bracketed or bare IPv6 literals
// and malformed ports fail: no registry host is an IP address.
func stripPort(host string) (string, bool) {
	switch strings.Count(host, ":") {
	case 0:
		return host, true
	case 1:
		name, port, _ := strings.Cut(host, ":")
		if port == "" || len(port) > 5 {
			return "", false
		}
		for _, c := range port {
			if c < '0' || c > '9' {
				return "", false
			}
		}
		return name, true
	}
	return "", false
}
