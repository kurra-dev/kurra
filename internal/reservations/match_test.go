package reservations

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestCovers(t *testing.T) {
	tests := []struct {
		eco           ecosystem.Ecosystem
		pattern, name string
		want          bool
	}{
		// npm
		{registries.NPM, "@acme", "@acme/foo", true},
		{registries.NPM, "@acme", "@ACME/Foo", true},
		{registries.NPM, "@acme", "@acmecorp/foo", false},
		{registries.NPM, "@acme", "acme", false},
		{registries.NPM, "@acme/foo", "@acme/foo", true},
		{registries.NPM, "@acme/foo", "@acme/foobar", false},
		{registries.NPM, "left-pad", "left-pad", true},
		{registries.NPM, "left-*", "left-pad", true},
		{registries.NPM, "left-*", "@left/pad", false},

		// Maven: dot-segment prefix, not string prefix
		{registries.Maven, "com.acme", "com.acme", true},
		{registries.Maven, "com.acme", "com.acme.billing", true},
		{registries.Maven, "com.acme", "com.acme.billing:api", true},
		{registries.Maven, "com.acme", "com.acme:api", true},
		{registries.Maven, "com.acme", "com.acmecorp", false},
		{registries.Maven, "com.acme", "com.acmecorp:api", false},
		{registries.Maven, "com.acme", "com", false},
		{registries.Maven, "com.acme.billing", "com.acme", false},
		{registries.Maven, "com.acme", "COM.Acme.Billing", true},

		// NuGet: segment-wise on ".", case-insensitive
		{registries.NuGet, "Contoso", "contoso", true},
		{registries.NuGet, "Contoso", "Contoso.Core", true},
		{registries.NuGet, "Contoso", "Contosoft", false},
		{registries.NuGet, "Contoso.*", "CONTOSO.Core.Utils", true},
		{registries.NuGet, "Contoso.Core", "Contoso", false},

		// Composer: vendor before "/"
		{registries.Composer, "Acme", "acme/widget", true},
		{registries.Composer, "acme", "acmecorp/widget", false},
		{registries.Composer, "acme", "acme", true},

		// Terraform: namespace
		{registries.Terraform, "acme", "acme/vpc/aws", true},
		{registries.Terraform, "acme", "ACME/vpc/aws", true},
		{registries.Terraform, "acme", "acme-labs/vpc/aws", false},

		// Go: path-segment prefix
		{registries.Go, "github.com/acme", "github.com/acme", true},
		{registries.Go, "github.com/acme", "github.com/acme/tool/v2", true},
		{registries.Go, "github.com/acme", "github.com/acmecorp/tool", false},
		{registries.Go, "github.com/Acme", "github.com/acme/x", true},
		// A GOPROXY-escaped name is the same module as its real path.
		{registries.Go, "github.com/azure", "github.com/!azure/x", true},
		{registries.Go, "github.com/Azure", "github.com/!azure/x", true},
		{registries.Go, "github.com/azure/x", "github.com/Azure/x", true},
		{registries.Go, "github.com/azurex", "github.com/!azure/x", false},

		// OCI: repository-name prefix on path segments
		{registries.Docker, "acme", "acme", true},
		{registries.Docker, "acme", "acme/app", true},
		{registries.Docker, "acme", "acme/team/app", true},
		{registries.Docker, "acme", "acmecorp/app", false},
		{registries.Docker, "acme/team", "acme/app", false},

		// Helm: literal chart-name prefix
		{registries.Helm, "acme", "acme", true},
		{registries.Helm, "acme", "acme-web", true},
		{registries.Helm, "acme", "acmeweb", true},
		{registries.Helm, "acme-", "acme", false},
		{registries.Helm, "acme*", "acme-web", true},
		{registries.Helm, "acme", "other-acme", false},

		// apt and rpm: glob
		{registries.Apt, "libacme*", "libacme-dev", true},
		{registries.Apt, "libacme*", "libacme", true},
		{registries.Apt, "libacme", "libacme-dev", false},
		{registries.Apt, "lib*-dev", "libacme-dev", true},
		{registries.Apt, "lib*-dev", "libacme-doc", false},
		{registries.RPM, "acme-*", "acme-server", true},
		{registries.RPM, "Acme", "acme", false}, // rpm names are case-sensitive

		// apk: glob, lowercase
		{registries.Apk, "acme-*", "acme-dev", true},
		{registries.Apk, "acme-*", "acme", false},
		{registries.Apk, "Acme", "acme", true},
		{registries.Apk, "py3-*", "py3-acme_tools", true},
		{registries.Apk, "libacme", "libacme-dev", false},

		// PyPI: PEP 503 normalisation
		{registries.PyPI, "Friendly_Bard", "friendly-bard", true},
		{registries.PyPI, "friendly-bard", "Friendly.Bard", true},
		{registries.PyPI, "friendly-bard", "friendly__.-bard", true},
		{registries.PyPI, "acme-*", "Acme_Tools", true},
		{registries.PyPI, "acme*", "acmetools", true},
		{registries.PyPI, "acme-*", "acmetools", false},

		// Cargo: "-" and "_" are the same, case-insensitive
		{registries.Cargo, "serde_json", "serde-json", true},
		{registries.Cargo, "serde-json", "SERDE_JSON", true},
		{registries.Cargo, "serde-*", "serde_derive", true},
		{registries.Cargo, "serde", "serde-json", false},

		// RubyGems: case-insensitive
		{registries.RubyGems, "Rails", "rails", true},
		{registries.RubyGems, "acme-*", "ACME-tools", true},
		{registries.RubyGems, "rails", "rails-html", false},

		// invalid pattern or unknown ecosystem covers nothing
		{registries.NPM, "@", "@x/y", false},
		{"nope", "x", "x", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.eco)+"/"+tc.pattern+"/"+tc.name, func(t *testing.T) {
			if got := Covers(tc.eco, tc.pattern, tc.name); got != tc.want {
				t.Fatalf("Covers(%q, %q, %q) = %v, want %v", tc.eco, tc.pattern, tc.name, got, tc.want)
			}
		})
	}
}

func TestOverlaps(t *testing.T) {
	tests := []struct {
		eco  ecosystem.Ecosystem
		a, b string
		want bool
	}{
		{registries.NPM, "@acme", "@acme", true},
		{registries.NPM, "@acme", "@acme/foo", true},
		{registries.NPM, "@acme/foo", "@acme", true},
		{registries.NPM, "@acme", "@acmecorp", false},
		{registries.NPM, "@acme/foo", "@acme/bar", false},
		{registries.NPM, "left-*", "left-pad", true},
		{registries.NPM, "left-*", "lef*", true},
		{registries.NPM, "left-*", "right-*", false},
		{registries.NPM, "acme", "@acme", false},

		{registries.Maven, "com.acme", "com.acme.billing", true},
		{registries.Maven, "com.acme.billing", "com.acme", true},
		{registries.Maven, "com.acme", "com.acme", true},
		{registries.Maven, "com.acme", "com.acmecorp", false},
		{registries.Maven, "com.acme.a", "com.acme.b", false},

		{registries.NuGet, "Contoso", "contoso.core", true},
		{registries.NuGet, "Contoso", "Contosoft", false},
		{registries.NuGet, "Contoso.*", "Contoso", true},

		{registries.Composer, "acme", "ACME", true},
		{registries.Composer, "acme", "acme2", false},

		{registries.Terraform, "acme", "ACME", true},
		{registries.Terraform, "acme", "acme-labs", false},

		{registries.Go, "github.com/acme", "github.com/acme/tool", true},
		{registries.Go, "github.com/acme", "github.com/acmecorp", false},
		{registries.Go, "github.com/acme/a", "github.com/acme/b", false},

		{registries.Docker, "acme", "acme/team", true},
		{registries.Docker, "acme", "acme-team", false},

		{registries.Helm, "acme", "acme-web", true},
		{registries.Helm, "acme-web", "acme", true},
		{registries.Helm, "acme", "beta", false},

		{registries.Apt, "libacme*", "libacme-dev", true},
		{registries.Apt, "lib*-dev", "libacme*", true},
		{registries.Apt, "lib*-dev", "libacme-doc", false},
		{registries.Apt, "a*b", "a*c", false},
		{registries.Apt, "a*b", "ab*", true}, // both match "ab"
		{registries.Apt, "*x", "y", false},   // invalid: leading wildcard

		{registries.PyPI, "Friendly_Bard", "friendly.bard", true},
		{registries.PyPI, "acme-*", "acme-tools", true},
		{registries.PyPI, "acme-*", "acme_tools", true},
		{registries.PyPI, "acme-*", "acmetools", false},
		{registries.PyPI, "acme*", "acmetools", true},

		{registries.Cargo, "serde_json", "serde-json", true},
		{registries.Cargo, "serde-*", "serde_json", true},
		{registries.Cargo, "serde-*", "tokio-*", false},

		{registries.RubyGems, "Rails", "rails", true},
		{registries.RubyGems, "rails", "rack", false},

		{registries.RPM, "Acme", "acme", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.eco)+"/"+tc.a+"/"+tc.b, func(t *testing.T) {
			if got := Overlaps(tc.eco, tc.a, tc.b); got != tc.want {
				t.Fatalf("Overlaps(%q, %q, %q) = %v, want %v", tc.eco, tc.a, tc.b, got, tc.want)
			}
			if got := Overlaps(tc.eco, tc.b, tc.a); got != tc.want {
				t.Fatalf("Overlaps(%q, %q, %q) = %v, want %v (not symmetric)", tc.eco, tc.b, tc.a, got, tc.want)
			}
		})
	}
}

func TestValidatePattern(t *testing.T) {
	long := strings.Repeat("a", MaxPatternLen+1)
	tests := []struct {
		eco     ecosystem.Ecosystem
		pattern string
		ok      bool
	}{
		{registries.NPM, "@acme", true},
		{registries.NPM, "@acme/foo", true},
		{registries.NPM, "@acme/foo/bar", false},
		{registries.NPM, "@/foo", false},
		{registries.NPM, "@acme/*", false},
		{registries.NPM, "*", false},
		{registries.NPM, "UPPER", true}, // folded
		{registries.NPM, "", false},
		{registries.NPM, "   ", false},
		{registries.NPM, long, false},
		{registries.NPM, "has space", false},

		{registries.Maven, "com.acme", true},
		{registries.Maven, "com..acme", false},
		{registries.Maven, ".com.acme", false},
		{registries.Maven, "com.acme.", false},
		{registries.Maven, "com.acme:api", false},
		{registries.Maven, "com.acme.*", false},

		{registries.NuGet, "Contoso", true},
		{registries.NuGet, "Contoso.*", true},
		{registries.NuGet, "Contoso*", false},
		{registries.NuGet, "Contoso.é", false},

		{registries.Composer, "acme", true},
		{registries.Composer, "acme/widget", false},
		{registries.Composer, "-acme", false},

		{registries.Terraform, "acme", true},
		{registries.Terraform, "acme/vpc", false},
		{registries.Terraform, "-acme", false},

		{registries.Go, "github.com/acme", true},
		{registries.Go, "acme", false}, // no dot in the first element
		{registries.Go, "github.com/acme/", false},
		{registries.Go, "github.com//acme", false},
		{registries.Go, "golang.org/toolchain", false},
		{registries.Go, "golang.org/toolchain/x", false},
		{registries.Go, "golang.org/x", true},

		{registries.Docker, "acme", true},
		{registries.Docker, "acme/team", true},
		{registries.Docker, "acme//team", false},
		{registries.Docker, "acme/-team", false},

		{registries.Helm, "acme", true},
		{registries.Helm, "acme*", true},
		{registries.Helm, "*", false},
		{registries.Helm, "ac me", false},

		{registries.Apt, "libacme*", true},
		{registries.Apt, "libacme-dev", true},
		{registries.Apt, "*dev", false},
		{registries.Apt, "lib**", false},
		{registries.Apt, "lib_acme", false},
		{registries.RPM, "Acme-*", true},
		{registries.Apk, "acme-*", true},
		{registries.Apk, "g++", true},
		{registries.Apk, "*dev", false},
		{registries.Apk, "lib**", false},
		{registries.Apk, "lib/acme", false},
		{registries.PyPI, "acme_tools", true},
		{registries.PyPI, "acme/tools", false},
		{registries.Cargo, "serde_json", true},
		{registries.Cargo, "serde.json", false},
		{registries.RubyGems, "acme.tools", true},

		{"nope", "acme", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.eco)+"/"+tc.pattern, func(t *testing.T) {
			err := ValidatePattern(tc.eco, tc.pattern)
			if (err == nil) != tc.ok {
				t.Fatalf("ValidatePattern(%q, %q) = %v, want ok=%v", tc.eco, tc.pattern, err, tc.ok)
			}
			if err != nil && !errors.Is(err, ErrInvalidPattern) {
				t.Fatalf("error %v does not wrap ErrInvalidPattern", err)
			}
		})
	}
}

func TestNormalizePatternAndName(t *testing.T) {
	tests := []struct {
		eco                       ecosystem.Ecosystem
		in, wantPattern, wantName string
	}{
		{registries.PyPI, "Friendly_Bard", "friendly-bard", "friendly-bard"},
		{registries.Cargo, "Serde_JSON", "serde-json", "serde-json"},
		{registries.NuGet, "Contoso.*", "contoso", "contoso"},
		{registries.Helm, "Acme*", "acme", "acme"},
		{registries.RPM, "Acme", "Acme", "Acme"},
		{registries.Maven, "Com.Acme", "com.acme", "com.acme"},
		{registries.Go, "github.com/Azure/x", "github.com/azure/x", "github.com/azure/x"},
		{registries.Go, "github.com/!azure/x", "github.com/azure/x", "github.com/azure/x"},
	}
	for _, tc := range tests {
		got, err := NormalizePattern(tc.eco, tc.in)
		if err != nil || got != tc.wantPattern {
			t.Errorf("NormalizePattern(%q, %q) = %q, %v; want %q", tc.eco, tc.in, got, err, tc.wantPattern)
		}
		if got := NormalizeName(tc.eco, tc.in); got != tc.wantName {
			t.Errorf("NormalizeName(%q, %q) = %q; want %q", tc.eco, tc.in, got, tc.wantName)
		}
	}
	if got := NormalizeName("nope", " X "); got != " X " {
		t.Errorf("unknown ecosystem changed the name: %q", got)
	}
}

func TestEveryEcosystemHasARule(t *testing.T) {
	for _, e := range registries.Ecosystems {
		if !ValidPatternEcosystem(ecosystem.Ecosystem(e)) {
			t.Errorf("ecosystem %q has no matching rule", e)
		}
	}
}

// Overlap must agree with brute force: two patterns overlap exactly when
// some name is covered by both.
func TestGlobsIntersectAgreesWithEnumeration(t *testing.T) {
	alphabet := []byte("ab")
	var names []string
	var gen func(prefix string, depth int)
	gen = func(prefix string, depth int) {
		names = append(names, prefix)
		if depth == 0 {
			return
		}
		for _, c := range alphabet {
			gen(prefix+string(c), depth-1)
		}
	}
	gen("", 6)

	globs := []string{"a", "a*", "*a", "a*b", "ab*", "*ab*", "b*a*", "aa", "a**b", "*", "ba*b", "a*a*a"}
	for _, x := range globs {
		for _, y := range globs {
			want := false
			for _, n := range names {
				if globMatch(x, n) && globMatch(y, n) {
					want = true
					break
				}
			}
			if got := globsIntersect(x, y); got != want {
				t.Errorf("globsIntersect(%q, %q) = %v, enumeration says %v", x, y, got, want)
			}
		}
	}
}
