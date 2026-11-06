package registries

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

func TestValidateSlug(t *testing.T) {
	tests := []struct {
		slug string
		ok   bool
	}{
		{"a", true},
		{"npmjs", true},
		{"maven-central", true},
		{"a1-b2", true},
		{"1", true},
		{"ab--cd", true},
		{strings.Repeat("a", 63), true},
		{"", false},
		{strings.Repeat("a", 64), false},
		{"-a", false},
		{"a-", false},
		{"-", false},
		{"A", false},
		{"aB", false},
		{"a_b", false},
		{"a.b", false},
		{"a b", false},
		{"a/b", false},
		{"é", false},
	}
	for _, tt := range tests {
		err := ValidateSlug(tt.slug)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateSlug(%q) = %v, want ok=%v", tt.slug, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("ValidateSlug(%q) error does not wrap ErrInvalidSlug: %v", tt.slug, err)
		}
	}
}

func TestValidateHostnameSlug(t *testing.T) {
	tests := []struct {
		slug string
		ok   bool
	}{
		{"acme-images", true},
		{"a", true},
		{"a-b--c", true}, // double hyphen only matters at positions 3-4
		{"ab-cd", true},
		{strings.Repeat("a", 63), true},
		{"xn--abc", false},
		{"xn--", false},
		{"ab--cd", false},
		{"--ab", false}, // also fails the base rule
		{"a--b", true},
		{"www", false},
		{"api", false},
		{"admin", false},
		{"console", false},
		{"kurra", false},
		{"registry", false},
		{"Upper", false},
		{strings.Repeat("a", 64), false},
		{"", false},
	}
	for _, tt := range tests {
		err := ValidateHostnameSlug(tt.slug)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateHostnameSlug(%q) = %v, want ok=%v", tt.slug, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("ValidateHostnameSlug(%q) error does not wrap ErrInvalidSlug: %v", tt.slug, err)
		}
	}
}

func TestValidateSlugForPicksRuleByAddressing(t *testing.T) {
	if err := ValidateSlugFor(AddressingPath, "www"); err != nil {
		t.Errorf("path slug www: %v", err)
	}
	if err := ValidateSlugFor(AddressingHostname, "www"); err == nil {
		t.Error("hostname slug www should be rejected")
	}
}

func TestValidateEcosystemSlug(t *testing.T) {
	if err := ValidateEcosystemSlug(ecosystem.Homebrew, "api"); !errors.Is(err, ErrInvalidSlug) {
		t.Errorf("homebrew slug api: %v, want ErrInvalidSlug", err)
	}
	for _, tc := range []struct {
		eco  ecosystem.Ecosystem
		slug string
	}{{ecosystem.Homebrew, "corp"}, {ecosystem.NPM, "api"}} {
		if err := ValidateEcosystemSlug(tc.eco, tc.slug); err != nil {
			t.Errorf("%s slug %s: %v", tc.eco, tc.slug, err)
		}
	}
}

func TestPinnedUpstream(t *testing.T) {
	for _, tc := range []struct {
		eco  ecosystem.Ecosystem
		raw  string
		want bool
	}{
		{ecosystem.Homebrew, "https://ghcr.io", true},
		{ecosystem.Homebrew, "https://ghcr.io/", true},
		{ecosystem.Homebrew, "https://ghcr.io/homebrew", false},
		{ecosystem.Homebrew, "http://ghcr.io", false},
		{ecosystem.Homebrew, "https://example.com", false},
		{ecosystem.Docker, "https://example.com/", true},
	} {
		if got := UpstreamAllowed(tc.eco, tc.raw); got != tc.want {
			t.Errorf("UpstreamAllowed(%s, %q) = %v, want %v", tc.eco, tc.raw, got, tc.want)
		}
	}
	if got := NormalizeUpstream(ecosystem.Homebrew, "https://ghcr.io/"); got != "https://ghcr.io" {
		t.Errorf("NormalizeUpstream(homebrew) = %q", got)
	}
	if got := NormalizeUpstream(ecosystem.Docker, "https://example.com/"); got != "https://example.com/" {
		t.Errorf("NormalizeUpstream(docker) = %q, want it unchanged", got)
	}
}

func TestParseBaseDomain(t *testing.T) {
	tests := []struct {
		in   string
		want BaseDomain
		ok   bool
	}{
		{"", "", true},
		{"  ", "", true},
		{"registry.example.com", "registry.example.com", true},
		{"Registry.Example.COM.", "registry.example.com", true},
		{"localhost", "localhost", true},
		{"bad_domain.com", "", false},
		{"a..b", "", false},
		{"-a.com", "", false},
		{"example.com:8080", "", false},
		{strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63), "", false},
	}
	for _, tt := range tests {
		got, err := ParseBaseDomain(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseBaseDomain(%q) = %q, %v; want %q ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestBaseDomainHostname(t *testing.T) {
	d, _ := ParseBaseDomain("registry.example.com")
	host, err := d.Hostname("acme")
	if err != nil || host != "acme.registry.example.com" {
		t.Fatalf("Hostname = %q, %v", host, err)
	}
	if _, err := BaseDomain("").Hostname("acme"); !errors.Is(err, ErrBaseDomainNotConfigured) {
		t.Fatalf("unconfigured: got %v", err)
	}
}

func TestPublicURL(t *testing.T) {
	host := Registry{Addressing: AddressingHostname, Hostname: "acme.registry.example.com", Ecosystem: ecosystem.Docker, Slug: "acme"}
	path := Registry{Addressing: AddressingPath, Ecosystem: ecosystem.NPM, Slug: "npmjs"}
	tests := []struct {
		r    Registry
		base string
		want string
	}{
		{host, "https://kurra.example.com", "https://acme.registry.example.com"},
		{host, "", "https://acme.registry.example.com"},
		{host, "http://localhost:8080", "http://acme.registry.example.com"},
		{path, "https://kurra.example.com", "https://kurra.example.com/npm/npmjs"},
		{path, "https://kurra.example.com/", "https://kurra.example.com/npm/npmjs"},
	}
	for _, tt := range tests {
		if got := PublicURL(tt.r, tt.base); got != tt.want {
			t.Errorf("PublicURL(%+v, %q) = %q, want %q", tt.r, tt.base, got, tt.want)
		}
	}
}
