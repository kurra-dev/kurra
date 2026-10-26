package registries

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// ErrInvalidHostname is wrapped by every custom hostname validation failure.
var ErrInvalidHostname = errors.New("registries: invalid hostname")

// ErrHostnameInUse is returned when a hostname is held by another registry,
// or reserved to another tenant.
var ErrHostnameInUse = errors.New("registries: hostname already in use")

func invalidHostname(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidHostname, fmt.Sprintf(format, args...))
}

// maxHostnameLength is the longest a DNS name can be.
const maxHostnameLength = 253

// HostnameKind says where a hostname of a registry comes from.
type HostnameKind string

const (
	// HostnamePlatform is <slug>.<base domain>, made with the registry. It
	// is never removed.
	HostnamePlatform HostnameKind = "platform"
	// HostnameCustom is a hostname the tenant chose.
	HostnameCustom HostnameKind = "custom"
)

// RegistryHostname is one host a hostname-addressed registry is reached on.
// Every one serves; the primary is the one clients are told to use.
type RegistryHostname struct {
	Hostname  string       `json:"hostname"`
	Kind      HostnameKind `json:"kind"`
	Primary   bool         `json:"primary"`
	CreatedAt time.Time    `json:"created_at"`
	// VerifiedAt is when the host's DNS was last confirmed to point at the
	// registry; nil for a host that needs no verification.
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
}

// HostnameStore keeps the hosts of hostname-addressed registries. Store
// implementations that have them also implement it.
type HostnameStore interface {
	// ListHostnames returns every host of the registry, the primary first.
	// ErrNotFound if the tenant has no such registry.
	ListHostnames(ctx context.Context, tenantID, registryID string) ([]RegistryHostname, error)

	// SetPrimaryHostname makes hostname the registry's primary, adding it as
	// a custom host first when the registry does not have it. The previous
	// primary keeps serving. ErrHostnameInUse if another registry holds the
	// name; ErrInvalid if the registry is not hostname-addressed.
	SetPrimaryHostname(ctx context.Context, tenantID, registryID, hostname string) (Registry, error)
}

// unroutableSuffixes are names that never resolve on the public internet, or
// resolve to the machine itself.
var unroutableSuffixes = []string{"localhost", "local", "internal", "localdomain", "home.arpa"}

// NormalizeHostname lowercases raw and drops surrounding space and one
// trailing dot, which is how every hostname is compared and stored.
func NormalizeHostname(raw string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
}

// Contains reports whether host is a name under the base domain (not the
// base domain itself).
func (d BaseDomain) Contains(host string) bool {
	return d.Configured() && strings.HasSuffix(host, "."+string(d))
}

// ValidateCustomHostname normalises raw (case and one trailing dot are
// ignored) and checks it can be a registry hostname. A name under the base
// domain must be exactly one valid label below it. Any other name must be a
// real subdomain: not an IP address, a public suffix or a registrable domain
// itself (a CNAME cannot sit there), and not a local name.
func ValidateCustomHostname(raw string, base BaseDomain) (string, error) {
	if !base.Configured() {
		return "", ErrBaseDomainNotConfigured
	}
	host := NormalizeHostname(raw)
	switch {
	case host == "":
		return "", invalidHostname("must not be empty")
	case len(host) > maxHostnameLength:
		return "", invalidHostname("must be at most %d characters", maxHostnameLength)
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if err := validateHostLabel(l); err != nil {
			return "", err
		}
	}
	if len(labels) < 2 {
		return "", invalidHostname("must be a full hostname such as docker.example.com")
	}
	if allDigits(labels[len(labels)-1]) {
		return "", invalidHostname("must not end in a number")
	}

	if host == string(base) {
		return "", invalidHostname("%q is the registry base domain", host)
	}
	if base.Contains(host) {
		label := strings.TrimSuffix(host, "."+string(base))
		if strings.Contains(label, ".") {
			return "", invalidHostname("under %q must be a single label", string(base))
		}
		if err := ValidateHostnameSlug(label); err != nil {
			return "", invalidHostname("%s", strings.TrimPrefix(err.Error(), ErrInvalidSlug.Error()+": "))
		}
		return host, nil
	}
	if strings.HasSuffix(string(base), "."+host) {
		return "", invalidHostname("%q contains the registry base domain", host)
	}

	for _, s := range unroutableSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return "", invalidHostname("must be a public name, not %q", "."+s)
		}
	}
	registrable, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || registrable == host {
		return "", invalidHostname("must be a subdomain such as docker.%s, not a domain itself", host)
	}
	return host, nil
}

// validateHostLabel is the rule for one label of a custom hostname: a
// lowercase DNS label that is not punycode and does not have hyphens in the
// third and fourth positions, as Terraform's host rules refuse.
func validateHostLabel(label string) error {
	if err := ValidateSlug(label); err != nil {
		return invalidHostname("label %q: %s", label, strings.TrimPrefix(err.Error(), ErrInvalidSlug.Error()+": "))
	}
	if strings.HasPrefix(label, "xn--") {
		return invalidHostname("label %q must not start with xn--", label)
	}
	if len(label) >= 4 && label[2:4] == "--" {
		return invalidHostname("label %q must not have hyphens in the third and fourth positions", label)
	}
	return nil
}

func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}
