// Package hostlistener serves hostname-addressed registries (Docker/OCI,
// Helm OCI, Terraform) on a listener of their own: <slug>.<base domain> is
// resolved to a registry, which is handed to the handler registered for its
// ecosystem.
package hostlistener

import (
	"strings"

	"github.com/kurra-dev/kurra/internal/registries"
)

// ParseHost extracts the registry slug from a Host header value. The host
// must be exactly one DNS label under base: any port is dropped, case and one
// trailing dot are ignored. IP literals, the bare base domain, nested labels
// and hosts outside the base domain are rejected.
func ParseHost(host string, base registries.BaseDomain) (slug string, ok bool) {
	if !base.Configured() {
		return "", false
	}
	host, ok = stripPort(host)
	if !ok {
		return "", false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	label, found := strings.CutSuffix(host, "."+string(base))
	if !found || strings.Contains(label, ".") {
		return "", false
	}
	if registries.ValidateSlug(label) != nil {
		return "", false
	}
	return label, true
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
