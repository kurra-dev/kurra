package typosquat

import (
	"context"
	"testing"
)

func TestNormalize(t *testing.T) {
	for _, tc := range []struct{ ecosystem, name, want string }{
		// Case and surrounding space never matter.
		{"npm", "  React ", "react"},
		{"npm", "@Types/Node", "@types/node"},
		{"maven", "Org.Apache.Commons:Commons-Lang3", "org.apache.commons:commons-lang3"},
		{"nuget", "Newtonsoft.Json", "newtonsoft.json"},
		{"rubygems", "Rails_Html-Sanitizer", "rails_html-sanitizer"},
		{"composer", "Symfony/Console", "symfony/console"},
		// PEP 503: runs of "-", "_" and "." are one separator.
		{"pypi", "Typing_Extensions", "typing-extensions"},
		{"pypi", "typing.extensions", "typing-extensions"},
		{"pypi", "typing--_.extensions", "typing-extensions"},
		// crates.io treats "-" and "_" as one name.
		{"cargo", "serde_json", "serde-json"},
		{"cargo", "Serde-JSON", "serde-json"},
		// A versioned Homebrew formula is the formula it versions.
		{"homebrew", "python@3.13", "python"},
		{"homebrew", "openssl@3", "openssl"},
		{"homebrew", "icu4c@78", "icu4c"},
		{"homebrew", "libsigc++@2", "libsigc++"},
		{"homebrew", "c++utilities", "c++utilities"},
		// A Go module's major version is not part of its name.
		{"go", "github.com/stretchr/testify/v2", "github.com/stretchr/testify"},
		{"go", "GitHub.com/Stretchr/Testify", "github.com/stretchr/testify"},
		{"go", "github.com/user/v2ray", "github.com/user/v2ray"},
		// Docker Hub's host and its implicit namespace are not part of an image's name.
		{"docker", "library/nginx", "nginx"},
		{"docker", "docker.io/library/nginx", "nginx"},
		{"docker", "index.docker.io/bitnami/redis", "bitnami/redis"},
		{"docker", "registry.example.com/library/nginx", "registry.example.com/library/nginx"},
		{"docker", "grafana/grafana", "grafana/grafana"},
		// A Terraform request's kind prefix is not part of the name.
		{"terraform", "providers/hashicorp/aws", "hashicorp/aws"},
		{"terraform", "modules/terraform-aws-modules/vpc/aws", "terraform-aws-modules/vpc/aws"},
		{"terraform", "hashicorp/aws", "hashicorp/aws"},
		// Helm charts keep their name.
		{"helm", "Kube-Prometheus-Stack", "kube-prometheus-stack"},
		{"npm", "", ""},
	} {
		if got := Normalize(tc.ecosystem, tc.name); got != tc.want {
			t.Errorf("Normalize(%s, %q) = %q, want %q", tc.ecosystem, tc.name, got, tc.want)
		}
		// Normalizing a normal form changes nothing, so an index and a lookup
		// that both normalize agree.
		if got := Normalize(tc.ecosystem, tc.want); got != tc.want {
			t.Errorf("Normalize(%s, %q) = %q, want it unchanged", tc.ecosystem, tc.want, got)
		}
	}
}

// ecosystemCase is an ecosystem's popular name as its list holds it, a
// lookalike as its mirror handler would hand it to the check, and the popular
// name spelled the other ways the registry accepts.
type ecosystemCase struct {
	ecosystem string
	popular   string
	lookalike string
	respelled []string
}

var ecosystemCases = []ecosystemCase{
	{"npm", "react", "raect", []string{"React"}},
	{"npm", "@babel/core", "@babell/core", nil},
	{"pypi", "typing-extensions", "typing-extentions", []string{"Typing_Extensions", "typing.extensions"}},
	{"rubygems", "rails", "rials", []string{"Rails"}},
	{"cargo", "serde-json", "serde_jsn", []string{"serde_json", "Serde-Json"}},
	{"composer", "symfony/console", "symfony/consol", []string{"Symfony/Console"}},
	{"nuget", "newtonsoft.json", "newtonsoft.jsn", []string{"Newtonsoft.Json"}},
	{"maven", "org.apache.commons:commons-text", "org.apche.commons:commons-text", []string{"Org.Apache.Commons:Commons-Text"}},
	{"go", "github.com/stretchr/testify", "github.com/strechr/testify", []string{"github.com/stretchr/testify/v2", "GitHub.com/Stretchr/Testify"}},
	{"docker", "nginx", "docker.io/library/ngnix", []string{"library/nginx", "docker.io/library/nginx"}},
	{"helm", "prometheus", "promethues", []string{"Prometheus"}},
	{"terraform", "hashicorp/aws", "providers/hashicrop/aws", []string{"providers/hashicorp/aws", "Hashicorp/AWS"}},
}

// For every ecosystem a lookalike of a popular name is flagged in the form its
// handler passes, and the popular name itself is clean however it is spelled.
func TestDetect_EveryEcosystemCatchesALookalikeAndSpareTheRealName(t *testing.T) {
	for _, tc := range ecosystemCases {
		t.Run(tc.ecosystem+" "+tc.popular, func(t *testing.T) {
			det := NewDetector(NewPopularityIndex(map[string][]string{tc.ecosystem: {tc.popular, "unrelated-package-name"}}))

			res, err := det.Detect(context.Background(), tc.ecosystem, tc.lookalike)
			if err != nil {
				t.Fatal(err)
			}
			if res.Score == 0 || res.Candidate != Normalize(tc.ecosystem, tc.popular) {
				t.Errorf("lookalike %q: %+v, want it flagged as a copy of %q", tc.lookalike, res, tc.popular)
			}

			for _, spelling := range append([]string{tc.popular}, tc.respelled...) {
				res, err := det.Detect(context.Background(), tc.ecosystem, spelling)
				if err != nil || res.Score != 0 {
					t.Errorf("the real name as %q: %+v, %v, want it clean", spelling, res, err)
				}
			}
		})
	}
}

// With thousands of popular names, ordinary packages sit a few edits from one.
// These are not taken for imitations: packages in a namespace one publisher owns,
// versions of one family, and names too short to tell from many others; while an
// added or dropped number, a changed namespace or a longer name still are.
func TestDetect_NamesThatAreNotLookalikes(t *testing.T) {
	index := map[string][]string{
		"npm":       {"@babel/core", "react", "left-pad"},
		"composer":  {"symfony/polyfill-php73", "symfony/clock", "requests"},
		"pypi":      {"requests", "numpy", "pip"},
		"docker":    {"grafana/grafana", "redis"},
		"terraform": {"terraform-aws-modules/vpc/aws", "hashicorp/aws"},
		"go":        {"github.com/stretchr/testify"},
		"maven":     {"org.apache.commons:commons-text"},
		"cargo":     {"serde-json", "cc", "wasi", "tokio"},
	}
	det := NewDetector(NewPopularityIndex(index))
	for _, tc := range []struct {
		ecosystem, name string
		flagged         bool
		why             string
	}{
		{"npm", "@babel/cor", false, "another package in the scope's own namespace"},
		{"npm", "@babel/core2", false, "another package in the scope's own namespace"},
		{"docker", "grafana/grafanb", false, "another image in the owner's namespace"},
		{"terraform", "terraform-aws-modules/vpd/aws", false, "another module in the namespace"},
		{"go", "github.com/stretchr/testifx", false, "another module of the same owner"},
		{"maven", "org.apache.commons:commons-txt", false, "another artifact of the group"},
		{"composer", "symfony/polyfill-php72", false, "a version of the same family"},
		{"composer", "symfony/clock-2", true, "an added number is not a sibling"},
		{"cargo", "tokio2", true, "an added number is not a sibling"},
		{"cargo", "tokii", true, "a five letter name one edit from a popular one"},
		{"cargo", "ccc", false, "too short to tell from other names"},
		{"cargo", "wasx", false, "a four letter name is too short to tell from other names"},
		{"pypi", "reqests", true, "one edit from a popular name"},
		{"pypi", "nunpy", true, "a transposition"},
		{"pypi", "pop", false, "too short to tell from other names"},
		{"npm", "@babell/core", true, "a typo in the namespace"},
		{"terraform", "hashicrop/aws", true, "a typo in the namespace"},
		{"composer", "symfony/clok", true, "Composer vendors are not reserved, so the package is judged"},
	} {
		res, err := det.Detect(context.Background(), tc.ecosystem, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if (res.Score > 0) != tc.flagged {
			t.Errorf("%s %q (%s): %+v, flagged = %v, want %v", tc.ecosystem, tc.name, tc.why, res, res.Score > 0, tc.flagged)
		}
	}
}

// Names past the target rank vouch for themselves, as popular packages, but are
// not what a lookalike is matched against.
func TestDetect_OnlyTheMostPopularNamesAreImitationTargets(t *testing.T) {
	names := []string{"express", "lodash", "momentjs", "chalkboard"}
	idx := NewPopularityIndex(map[string][]string{"npm": names}, WithTargetRank(2))
	det := NewDetector(idx)
	for _, tc := range []struct {
		name    string
		flagged bool
	}{
		{"expres", true},      // one edit from the most popular
		{"lodahs", true},      // a transposition of the second
		{"momentjs", false},   // popular, past the rank: itself, not a lookalike
		{"momentj", false},    // one edit from a name past the rank
		{"chalkboard", false}, // popular itself
		{"chalkboar", false},
	} {
		res, err := det.Detect(context.Background(), "npm", tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if (res.Score > 0) != tc.flagged {
			t.Errorf("%q: %+v, flagged = %v, want %v", tc.name, res, res.Score > 0, tc.flagged)
		}
	}
	if !idx.Has("npm") || !idx.Contains("npm", "chalkboard") {
		t.Error("a name past the target rank is still on the list")
	}

	all := NewDetector(NewPopularityIndex(map[string][]string{"npm": names}, WithTargetRank(0)))
	if res, _ := all.Detect(context.Background(), "npm", "momentj"); res.Score == 0 {
		t.Error("with no target rank, every name is a target")
	}
}

func TestMaskNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"polyfill-php72":       "polyfill-php#",
		"manifest-6.0.400.msi": "manifest-#.#.#.msi",
		"requests":             "requests",
		"a1b22c":               "a#b#c",
		"":                     "",
	} {
		if got := maskNumbers(in); got != want {
			t.Errorf("maskNumbers(%q) = %q, want %q", in, got, want)
		}
	}
}

// An ecosystem the index holds no names for is reported as having none, so a
// clean result there is not taken for a comparison.
func TestHasData(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"npm": {"react"}, "pypi": {}, "cargo": {"", "  "}})
	for ecosystem, want := range map[string]bool{"npm": true, "pypi": false, "cargo": false, "go": false} {
		if got := idx.Has(ecosystem); got != want {
			t.Errorf("Has(%s) = %v, want %v", ecosystem, got, want)
		}
	}
	idx.Refresh("go", []string{"github.com/stretchr/testify"})
	if !idx.Has("go") {
		t.Error("Has(go) after Refresh = false")
	}

	checker := NewChecker(NewDetector(idx))
	if !checker.HasReputationData("npm") || checker.HasReputationData("pypi") {
		t.Errorf("the checker's coverage is npm=%v pypi=%v, want npm=true pypi=false", checker.HasReputationData("npm"), checker.HasReputationData("pypi"))
	}
}
