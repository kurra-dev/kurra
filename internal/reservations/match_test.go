package reservations

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

func TestCovers(t *testing.T) {
	tests := []struct {
		eco           ecosystem.Ecosystem
		pattern, name string
		want          bool
	}{
		// npm
		{ecosystem.NPM, "@acme", "@acme/foo", true},
		{ecosystem.NPM, "@acme", "@ACME/Foo", true},
		{ecosystem.NPM, "@acme", "@acmecorp/foo", false},
		{ecosystem.NPM, "@acme", "acme", false},
		{ecosystem.NPM, "@acme/foo", "@acme/foo", true},
		{ecosystem.NPM, "@acme/foo", "@acme/foobar", false},
		{ecosystem.NPM, "left-pad", "left-pad", true},
		{ecosystem.NPM, "left-*", "left-pad", true},
		{ecosystem.NPM, "left-*", "@left/pad", false},

		// Maven: dot-segment prefix, not string prefix
		{ecosystem.Maven, "com.acme", "com.acme", true},
		{ecosystem.Maven, "com.acme", "com.acme.billing", true},
		{ecosystem.Maven, "com.acme", "com.acme.billing:api", true},
		{ecosystem.Maven, "com.acme", "com.acme:api", true},
		{ecosystem.Maven, "com.acme", "com.acmecorp", false},
		{ecosystem.Maven, "com.acme", "com.acmecorp:api", false},
		{ecosystem.Maven, "com.acme", "com", false},
		{ecosystem.Maven, "com.acme.billing", "com.acme", false},
		{ecosystem.Maven, "com.acme", "COM.Acme.Billing", true},

		// NuGet: segment-wise on ".", case-insensitive
		{ecosystem.NuGet, "Contoso", "contoso", true},
		{ecosystem.NuGet, "Contoso", "Contoso.Core", true},
		{ecosystem.NuGet, "Contoso", "Contosoft", false},
		{ecosystem.NuGet, "Contoso.*", "CONTOSO.Core.Utils", true},
		{ecosystem.NuGet, "Contoso.Core", "Contoso", false},

		// Composer: vendor before "/"
		{ecosystem.Composer, "Acme", "acme/widget", true},
		{ecosystem.Composer, "acme", "acmecorp/widget", false},
		{ecosystem.Composer, "acme", "acme", true},

		// Terraform: namespace
		{ecosystem.Terraform, "acme", "acme/vpc/aws", true},
		{ecosystem.Terraform, "acme", "ACME/vpc/aws", true},
		{ecosystem.Terraform, "acme", "acme-labs/vpc/aws", false},

		// Go: path-segment prefix
		{ecosystem.Go, "github.com/acme", "github.com/acme", true},
		{ecosystem.Go, "github.com/acme", "github.com/acme/tool/v2", true},
		{ecosystem.Go, "github.com/acme", "github.com/acmecorp/tool", false},
		{ecosystem.Go, "github.com/Acme", "github.com/acme/x", true},
		// A GOPROXY-escaped name is the same module as its real path.
		{ecosystem.Go, "github.com/azure", "github.com/!azure/x", true},
		{ecosystem.Go, "github.com/Azure", "github.com/!azure/x", true},
		{ecosystem.Go, "github.com/azure/x", "github.com/Azure/x", true},
		{ecosystem.Go, "github.com/azurex", "github.com/!azure/x", false},

		// OCI: repository-name prefix on path segments
		{ecosystem.Docker, "acme", "acme", true},
		{ecosystem.Docker, "acme", "acme/app", true},
		{ecosystem.Docker, "acme", "acme/team/app", true},
		{ecosystem.Docker, "acme", "acmecorp/app", false},
		{ecosystem.Docker, "acme/team", "acme/app", false},

		// Helm: literal chart-name prefix
		{ecosystem.Helm, "acme", "acme", true},
		{ecosystem.Helm, "acme", "acme-web", true},
		{ecosystem.Helm, "acme", "acmeweb", true},
		{ecosystem.Helm, "acme-", "acme", false},
		{ecosystem.Helm, "acme*", "acme-web", true},
		{ecosystem.Helm, "acme", "other-acme", false},

		// apt and rpm: glob
		{ecosystem.Apt, "libacme*", "libacme-dev", true},
		{ecosystem.Apt, "libacme*", "libacme", true},
		{ecosystem.Apt, "libacme", "libacme-dev", false},
		{ecosystem.Apt, "lib*-dev", "libacme-dev", true},
		{ecosystem.Apt, "lib*-dev", "libacme-doc", false},
		{ecosystem.RPM, "acme-*", "acme-server", true},
		{ecosystem.RPM, "Acme", "acme", false}, // rpm names are case-sensitive

		// apk: glob, lowercase
		{ecosystem.Apk, "acme-*", "acme-dev", true},
		{ecosystem.Apk, "acme-*", "acme", false},
		{ecosystem.Apk, "Acme", "acme", true},
		{ecosystem.Apk, "py3-*", "py3-acme_tools", true},
		{ecosystem.Apk, "libacme", "libacme-dev", false},

		// PyPI: PEP 503 normalisation
		{ecosystem.PyPI, "Friendly_Bard", "friendly-bard", true},
		{ecosystem.PyPI, "friendly-bard", "Friendly.Bard", true},
		{ecosystem.PyPI, "friendly-bard", "friendly__.-bard", true},
		{ecosystem.PyPI, "acme-*", "Acme_Tools", true},
		{ecosystem.PyPI, "acme*", "acmetools", true},
		{ecosystem.PyPI, "acme-*", "acmetools", false},

		// Cargo: "-" and "_" are the same, case-insensitive
		{ecosystem.Cargo, "serde_json", "serde-json", true},
		{ecosystem.Cargo, "serde-json", "SERDE_JSON", true},
		{ecosystem.Cargo, "serde-*", "serde_derive", true},
		{ecosystem.Cargo, "serde", "serde-json", false},

		// RubyGems: case-insensitive
		{ecosystem.RubyGems, "Rails", "rails", true},
		{ecosystem.RubyGems, "acme-*", "ACME-tools", true},
		{ecosystem.RubyGems, "rails", "rails-html", false},

		// invalid pattern or unknown ecosystem covers nothing
		{ecosystem.NPM, "@", "@x/y", false},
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
		{ecosystem.NPM, "@acme", "@acme", true},
		{ecosystem.NPM, "@acme", "@acme/foo", true},
		{ecosystem.NPM, "@acme/foo", "@acme", true},
		{ecosystem.NPM, "@acme", "@acmecorp", false},
		{ecosystem.NPM, "@acme/foo", "@acme/bar", false},
		{ecosystem.NPM, "left-*", "left-pad", true},
		{ecosystem.NPM, "left-*", "lef*", true},
		{ecosystem.NPM, "left-*", "right-*", false},
		{ecosystem.NPM, "acme", "@acme", false},

		{ecosystem.Maven, "com.acme", "com.acme.billing", true},
		{ecosystem.Maven, "com.acme.billing", "com.acme", true},
		{ecosystem.Maven, "com.acme", "com.acme", true},
		{ecosystem.Maven, "com.acme", "com.acmecorp", false},
		{ecosystem.Maven, "com.acme.a", "com.acme.b", false},

		{ecosystem.NuGet, "Contoso", "contoso.core", true},
		{ecosystem.NuGet, "Contoso", "Contosoft", false},
		{ecosystem.NuGet, "Contoso.*", "Contoso", true},

		{ecosystem.Composer, "acme", "ACME", true},
		{ecosystem.Composer, "acme", "acme2", false},

		{ecosystem.Terraform, "acme", "ACME", true},
		{ecosystem.Terraform, "acme", "acme-labs", false},

		{ecosystem.Go, "github.com/acme", "github.com/acme/tool", true},
		{ecosystem.Go, "github.com/acme", "github.com/acmecorp", false},
		{ecosystem.Go, "github.com/acme/a", "github.com/acme/b", false},

		{ecosystem.Docker, "acme", "acme/team", true},
		{ecosystem.Docker, "acme", "acme-team", false},

		{ecosystem.Helm, "acme", "acme-web", true},
		{ecosystem.Helm, "acme-web", "acme", true},
		{ecosystem.Helm, "acme", "beta", false},

		{ecosystem.Apt, "libacme*", "libacme-dev", true},
		{ecosystem.Apt, "lib*-dev", "libacme*", true},
		{ecosystem.Apt, "lib*-dev", "libacme-doc", false},
		{ecosystem.Apt, "a*b", "a*c", false},
		{ecosystem.Apt, "a*b", "ab*", true}, // both match "ab"
		{ecosystem.Apt, "*x", "y", false},   // invalid: leading wildcard

		{ecosystem.PyPI, "Friendly_Bard", "friendly.bard", true},
		{ecosystem.PyPI, "acme-*", "acme-tools", true},
		{ecosystem.PyPI, "acme-*", "acme_tools", true},
		{ecosystem.PyPI, "acme-*", "acmetools", false},
		{ecosystem.PyPI, "acme*", "acmetools", true},

		{ecosystem.Cargo, "serde_json", "serde-json", true},
		{ecosystem.Cargo, "serde-*", "serde_json", true},
		{ecosystem.Cargo, "serde-*", "tokio-*", false},

		{ecosystem.RubyGems, "Rails", "rails", true},
		{ecosystem.RubyGems, "rails", "rack", false},

		{ecosystem.RPM, "Acme", "acme", false},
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
		{ecosystem.NPM, "@acme", true},
		{ecosystem.NPM, "@acme/foo", true},
		{ecosystem.NPM, "@acme/foo/bar", false},
		{ecosystem.NPM, "@/foo", false},
		{ecosystem.NPM, "@acme/*", false},
		{ecosystem.NPM, "*", false},
		{ecosystem.NPM, "UPPER", true}, // folded
		{ecosystem.NPM, "", false},
		{ecosystem.NPM, "   ", false},
		{ecosystem.NPM, long, false},
		{ecosystem.NPM, "has space", false},

		{ecosystem.Maven, "com.acme", true},
		{ecosystem.Maven, "com..acme", false},
		{ecosystem.Maven, ".com.acme", false},
		{ecosystem.Maven, "com.acme.", false},
		{ecosystem.Maven, "com.acme:api", false},
		{ecosystem.Maven, "com.acme.*", false},

		{ecosystem.NuGet, "Contoso", true},
		{ecosystem.NuGet, "Contoso.*", true},
		{ecosystem.NuGet, "Contoso*", false},
		{ecosystem.NuGet, "Contoso.é", false},

		{ecosystem.Composer, "acme", true},
		{ecosystem.Composer, "acme/widget", false},
		{ecosystem.Composer, "-acme", false},

		{ecosystem.Terraform, "acme", true},
		{ecosystem.Terraform, "acme/vpc", false},
		{ecosystem.Terraform, "-acme", false},

		{ecosystem.Go, "github.com/acme", true},
		{ecosystem.Go, "acme", false}, // no dot in the first element
		{ecosystem.Go, "github.com/acme/", false},
		{ecosystem.Go, "github.com//acme", false},
		{ecosystem.Go, "golang.org/toolchain", false},
		{ecosystem.Go, "golang.org/toolchain/x", false},
		{ecosystem.Go, "golang.org/x", true},

		{ecosystem.Docker, "acme", true},
		{ecosystem.Docker, "acme/team", true},
		{ecosystem.Docker, "acme//team", false},
		{ecosystem.Docker, "acme/-team", false},

		{ecosystem.Helm, "acme", true},
		{ecosystem.Helm, "acme*", true},
		{ecosystem.Helm, "*", false},
		{ecosystem.Helm, "ac me", false},

		{ecosystem.Apt, "libacme*", true},
		{ecosystem.Apt, "libacme-dev", true},
		{ecosystem.Apt, "*dev", false},
		{ecosystem.Apt, "lib**", false},
		{ecosystem.Apt, "lib_acme", false},
		{ecosystem.RPM, "Acme-*", true},
		{ecosystem.Apk, "acme-*", true},
		{ecosystem.Apk, "g++", true},
		{ecosystem.Apk, "*dev", false},
		{ecosystem.Apk, "lib**", false},
		{ecosystem.Apk, "lib/acme", false},
		{ecosystem.PyPI, "acme_tools", true},
		{ecosystem.PyPI, "acme/tools", false},
		{ecosystem.Cargo, "serde_json", true},
		{ecosystem.Cargo, "serde.json", false},
		{ecosystem.RubyGems, "acme.tools", true},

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
		{ecosystem.PyPI, "Friendly_Bard", "friendly-bard", "friendly-bard"},
		{ecosystem.Cargo, "Serde_JSON", "serde-json", "serde-json"},
		{ecosystem.NuGet, "Contoso.*", "contoso", "contoso"},
		{ecosystem.Helm, "Acme*", "acme", "acme"},
		{ecosystem.RPM, "Acme", "Acme", "Acme"},
		{ecosystem.Maven, "Com.Acme", "com.acme", "com.acme"},
		{ecosystem.Go, "github.com/Azure/x", "github.com/azure/x", "github.com/azure/x"},
		{ecosystem.Go, "github.com/!azure/x", "github.com/azure/x", "github.com/azure/x"},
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
	for _, e := range ecosystem.Names() {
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
