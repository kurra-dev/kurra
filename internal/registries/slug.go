package registries

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// MaxSlugLength is the longest a DNS label can be.
const MaxSlugLength = 63

// ErrInvalidSlug is wrapped by every slug validation failure.
var ErrInvalidSlug = errors.New("registries: invalid slug")

func invalidSlug(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSlug, fmt.Sprintf(format, args...))
}

// ValidateSlug checks the rule every slug follows: a lowercase DNS label
// (a-z, 0-9 and hyphen, no leading or trailing hyphen), 1 to 63 characters.
func ValidateSlug(slug string) error {
	if slug == "" {
		return invalidSlug("must not be empty")
	}
	if len(slug) > MaxSlugLength {
		return invalidSlug("must be at most %d characters", MaxSlugLength)
	}
	for _, c := range slug {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return invalidSlug("may only contain lowercase letters, digits and hyphens")
		}
	}
	if slug[0] == '-' || slug[len(slug)-1] == '-' {
		return invalidSlug("must not start or end with a hyphen")
	}
	return nil
}

// reservedLabels are host labels the platform keeps for itself. A
// hostname-addressed slug becomes a host under the registry base domain,
// where these could be mistaken for, or collide with, platform hosts.
var reservedLabels = map[string]bool{
	"www": true, "api": true, "admin": true, "console": true, "app": true,
	"auth": true, "login": true, "sso": true, "static": true, "assets": true,
	"cdn": true, "docs": true, "status": true, "support": true, "help": true,
	"mail": true, "smtp": true, "ftp": true, "ns": true, "ns1": true, "ns2": true,
	"dashboard": true, "billing": true, "metrics": true, "grafana": true,
	"registry": true, "registries": true, "kurra": true, "localhost": true,
	"git": true, "ci": true, "internal": true, "root": true, "test": true,
}

// IsReservedLabel reports whether slug is a platform-reserved host label.
func IsReservedLabel(slug string) bool { return reservedLabels[slug] }

// ValidateHostnameSlug is ValidateSlug plus the rules for a slug that
// becomes a host label: no "xn--" prefix (punycode) and no "--" at
// positions 3-4 (both rejected by Terraform's host rules), and not a
// reserved label.
func ValidateHostnameSlug(slug string) error {
	if err := ValidateSlug(slug); err != nil {
		return err
	}
	if strings.HasPrefix(slug, "xn--") {
		return invalidSlug("must not start with xn--")
	}
	if len(slug) >= 4 && slug[2:4] == "--" {
		return invalidSlug("must not have hyphens in the third and fourth positions")
	}
	if reservedLabels[slug] {
		return invalidSlug("%q is reserved", slug)
	}
	return nil
}

// reservedEcosystemSlugs are path-addressed slugs an ecosystem's own routes
// use: /homebrew/api/ is the formula metadata route.
var reservedEcosystemSlugs = map[ecosystem.Ecosystem]map[string]bool{
	ecosystem.Homebrew: {"api": true},
}

// ValidateEcosystemSlug refuses a slug that eco's routes keep for themselves.
func ValidateEcosystemSlug(eco ecosystem.Ecosystem, slug string) error {
	if reservedEcosystemSlugs[eco][slug] {
		return invalidSlug("%q is reserved for %s", slug, eco)
	}
	return nil
}

// ValidateSlugFor validates slug for a registry of the given addressing.
func ValidateSlugFor(addressing Addressing, slug string) error {
	if addressing == AddressingHostname {
		return ValidateHostnameSlug(slug)
	}
	return ValidateSlug(slug)
}
