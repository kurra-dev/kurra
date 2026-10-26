package registries

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateCustomHostname(t *testing.T) {
	const base = BaseDomain("registry.example.com")

	valid := map[string]string{
		"docker.acme.com":                  "docker.acme.com",
		"Docker.Acme.COM":                  "docker.acme.com",
		"docker.acme.com.":                 "docker.acme.com",
		"  docker.acme.com ":               "docker.acme.com",
		"a.b.c.acme.co.uk":                 "a.b.c.acme.co.uk",
		"registry-1.acme.io":               "registry-1.acme.io",
		"acme-docker.registry.example.com": "acme-docker.registry.example.com",
		"ACME.registry.example.com":        "acme.registry.example.com",
	}
	for in, want := range valid {
		got, err := ValidateCustomHostname(in, base)
		if err != nil || got != want {
			t.Errorf("ValidateCustomHostname(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	invalid := []string{
		"",
		"docker",                               // one label
		"acme.com",                             // a registrable domain, a CNAME cannot sit there
		"co.uk",                                // a public suffix
		"com",                                  // a public suffix
		"docker.acme.com:8443",                 // port
		"https://docker.acme.com",              // scheme
		"docker.acme.com/path",                 // path
		"docker_1.acme.com",                    // underscore
		"-docker.acme.com",                     // leading hyphen
		"docker-.acme.com",                     // trailing hyphen
		"docker..acme.com",                     // empty label
		"xn--docker-9xa.acme.com",              // punycode
		"do--cker.acme.com",                    // hyphens in positions 3 and 4
		"dócker.acme.com",                      // non-ASCII
		"192.168.1.1",                          // IP address
		"docker.acme.123",                      // numeric TLD
		"docker.localhost",                     // local names
		"docker.acme.local",                    //
		"docker.acme.internal",                 //
		"registry.example.com",                 // the base domain itself
		"a.b.registry.example.com",             // more than one label under the base domain
		"www.registry.example.com",             // reserved label under the base domain
		"example.com",                          // a parent of the base domain
		strings.Repeat("a", 64) + ".acme.com",  // label too long
		strings.Repeat("a.", 130) + "acme.com", // name too long
	}
	for _, in := range invalid {
		got, err := ValidateCustomHostname(in, base)
		if !errors.Is(err, ErrInvalidHostname) {
			t.Errorf("ValidateCustomHostname(%q) = %q, %v; want ErrInvalidHostname", in, got, err)
		}
	}

	if _, err := ValidateCustomHostname("docker.acme.com", ""); !errors.Is(err, ErrBaseDomainNotConfigured) {
		t.Errorf("no base domain: err = %v, want ErrBaseDomainNotConfigured", err)
	}
}

func TestBaseDomainContains(t *testing.T) {
	const base = BaseDomain("registry.example.com")
	for host, want := range map[string]bool{
		"a.registry.example.com":      true,
		"a.b.registry.example.com":    true,
		"registry.example.com":        false,
		"aregistry.example.com":       false,
		"a.registry.example.com.evil": false,
	} {
		if got := base.Contains(host); got != want {
			t.Errorf("Contains(%q) = %v, want %v", host, got, want)
		}
	}
	if BaseDomain("").Contains("a.b") {
		t.Error("an unconfigured base domain contains nothing")
	}
}
