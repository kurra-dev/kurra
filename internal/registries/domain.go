package registries

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ErrBaseDomainNotConfigured is returned when a hostname-addressed registry
// is requested but no registry base domain is configured
// (KURRA_REGISTRY_BASE_DOMAIN).
var ErrBaseDomainNotConfigured = errors.New("registries: hostname-addressed registries need a registry base domain (KURRA_REGISTRY_BASE_DOMAIN)")

// BaseDomain is the DNS domain hostname-addressed registries live under:
// <slug>.<base domain>. The zero value means none is configured.
type BaseDomain string

// ParseBaseDomain normalises and validates a configured base domain. An
// empty string is valid and yields the unconfigured zero value.
func ParseBaseDomain(s string) (BaseDomain, error) {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "."))
	if s == "" {
		return "", nil
	}
	if len(s) > 253-MaxSlugLength-1 {
		return "", fmt.Errorf("registries: registry base domain %q is too long", s)
	}
	for _, label := range strings.Split(s, ".") {
		if err := ValidateSlug(label); err != nil {
			return "", fmt.Errorf("registries: registry base domain %q: %w", s, err)
		}
	}
	return BaseDomain(s), nil
}

// Configured reports whether a base domain is set.
func (d BaseDomain) Configured() bool { return d != "" }

// Hostname returns the public host for a hostname-addressed slug.
func (d BaseDomain) Hostname(slug string) (string, error) {
	if !d.Configured() {
		return "", ErrBaseDomainNotConfigured
	}
	return slug + "." + string(d), nil
}

// HostnameScheme is the scheme clients use for a hostname-addressed
// registry: https unless apiBaseURL, the instance's own base URL
// (KURRA_BASE_URL), is plain http (a dev setup).
func HostnameScheme(apiBaseURL string) string {
	if u, err := url.Parse(strings.TrimRight(apiBaseURL, "/")); err == nil && u.Scheme == "http" {
		return "http"
	}
	return "https"
}

// PublicURL is the URL clients use for r. Hostname-addressed registries get
// <HostnameScheme>://<hostname>; path addressed ones get
// <apiBaseURL>/<ecosystem>/<slug>. apiBaseURL may be empty.
func PublicURL(r Registry, apiBaseURL string) string {
	apiBaseURL = strings.TrimRight(apiBaseURL, "/")
	if r.Addressing == AddressingHostname {
		return HostnameScheme(apiBaseURL) + "://" + r.Hostname
	}
	return apiBaseURL + "/" + string(r.Ecosystem) + "/" + r.Slug
}
