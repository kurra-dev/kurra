package homebrewpackage

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRepository(t *testing.T) {
	for formula, want := range map[string]string{
		"jq":          "homebrew/core/jq",
		"openssl@3":   "homebrew/core/openssl/3",
		"libsigc++@2": "homebrew/core/libsigcxx/2",
		"gtk+3":       "homebrew/core/gtkx3",
		"python@3.13": "homebrew/core/python/3.13",
		PortableRuby:  "homebrew/core/portable-ruby",
	} {
		if got := Repository(formula); got != want {
			t.Errorf("Repository(%q) = %q, want %q", formula, got, want)
		}
	}
}

func TestValidFormula(t *testing.T) {
	for _, name := range []string{"jq", "openssl@3", "libsigc++@2", "afl++", "python@3.13", "dvd+rw-tools", "7zip"} {
		if !ValidFormula(name) {
			t.Errorf("ValidFormula(%q) = false", name)
		}
	}
	for _, name := range []string{"", "Jq", "-jq", "a@b@c", "a/b", "jq@", "j q", strings.Repeat("a", 101)} {
		if ValidFormula(name) {
			t.Errorf("ValidFormula(%q) = true", name)
		}
	}
}

func TestCandidates(t *testing.T) {
	for _, tc := range []struct {
		repo string
		want []string
	}{
		{"homebrew/core/jq", []string{"jq"}},
		{"homebrew/core/openssl/3", []string{"openssl@3"}},
		{"homebrew/core/libsigcxx/2", []string{"libsigcxx@2", "libsigc+x@2", "libsigcx+@2", "libsigc++@2"}},
		// Each x may have been a +, but a name cannot start with one.
		{"homebrew/core/xxx", []string{"xxx", "x+x", "xx+", "x++"}},
		{LegacyPortableRubyRepository, []string{PortableRuby}},
		{"homebrew/core/xxxx", nil},
		{"homebrew/core/", nil},
		{"homebrew/core/a/b/c", nil},
		{"homebrew/cask/jq", nil},
		{"library/jq", nil},
	} {
		got := Candidates(tc.repo)
		slices.Sort(got)
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("Candidates(%q) = %q, want %q", tc.repo, got, want)
		}
		for _, c := range got {
			if Repository(c) != tc.repo && tc.repo != LegacyPortableRubyRepository {
				t.Errorf("candidate %q of %q maps to %q", c, tc.repo, Repository(c))
			}
		}
	}
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseIndex(t *testing.T) {
	for _, tc := range []struct {
		file, repo string
		want       Index
	}{
		{"jq-1.8.2-1.json", "homebrew/core/jq", Index{
			Formula: "jq", Version: "1.8.2", Rebuild: 1, License: "MIT",
			Bottles: []Bottle{
				{"sha256:d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab", "arm64_linux"},
				{"sha256:ef70e236f58a8a781436ee400f9bdf847ad7d12e75115871fb6a94b9214a1a41", "arm64_sequoia"},
				{"sha256:39f30266edd431962b606353091035a9cec9a61437252f448a3a8cf69dbc0551", "arm64_sonoma"},
			},
		}},
		// Pushed before brew recorded licences, and a revision in the version.
		{"node-16.0.0_1.json", "homebrew/core/node", Index{
			Formula: "node", Version: "16.0.0_1",
			Bottles: []Bottle{
				{"sha256:f2529dfd77086b031a469b4c910ca70feba5e3d6947ca387dedd8fc69cb30da2", "catalina"},
				{"sha256:bd9fd9ac3e62b8c2309a1d25659a4f3920a918413321280426de8e6d8fac6de0", "mojave"},
				{"sha256:1e8f57059c81e915a269034a093db9e119e6c3510762b338b7959c371ab6eca5", "arm64_big_sur"},
			},
		}},
		{"libsigcxx2-2.12.1.json", "homebrew/core/libsigcxx/2", Index{
			Formula: "libsigc++@2", Version: "2.12.1", License: "LGPL-2.1-or-later",
			Bottles: []Bottle{
				{"sha256:08f2f15b878a71707163d2f49adda77e59e4015cad55dac1d54bda3d33224f1c", "arm64_linux"},
				{"sha256:0eb7a34afb68af5d9ea00a5d0211d4768d3e90bbf16c286b450e682ec7c007af", "arm64_sequoia"},
				{"sha256:af4c5de76ebf9469808c9c278dbe877160125e0121757234d212a3841a01b2ac", "arm64_sonoma"},
			},
		}},
		{"portable-ruby-legacy-3.3.5.json", LegacyPortableRubyRepository, Index{
			Formula: PortableRuby, Version: "3.3.5", License: "Ruby",
			Bottles: []Bottle{
				{"sha256:e7340e4a1d7cc0f113686e461b93114270848cb14676e9037a1a2ff3b1a0ff32", "arm64_big_sur"},
				{"sha256:e02b387d80f10c835df15115360b0b5deb8e35f8967c7e68c9942af046023209", "el_capitan"},
				{"sha256:bd08b92d6725f9216fc3c2458ffd174d5468d43d47dd0fcaeb5109e3008fd40b", "x86_64_linux"},
			},
		}},
	} {
		got, err := ParseIndex(tc.repo, fixture(t, tc.file))
		if err != nil {
			t.Errorf("%s: %v", tc.file, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.file, got, tc.want)
		}
	}
}

func TestParseIndex_LicenseFromBottles(t *testing.T) {
	body := strings.Replace(string(fixture(t, "jq-1.8.2-1.json")), `"org.opencontainers.image.licenses": "MIT",`, "", 1)
	ix, err := ParseIndex("homebrew/core/jq", []byte(body))
	if err != nil || ix.License != "MIT" {
		t.Fatalf("ParseIndex = %+v, %v; want licence MIT from the bottles", ix, err)
	}
	mixed := strings.Replace(body, `"sh.brew.license": "MIT"`, `"sh.brew.license": "Apache-2.0"`, 1)
	if ix, err := ParseIndex("homebrew/core/jq", []byte(mixed)); err != nil || ix.License != "" {
		t.Fatalf("ParseIndex = %+v, %v; want no licence when the bottles disagree", ix, err)
	}
}

func TestParseIndex_Refuses(t *testing.T) {
	jq := string(fixture(t, "jq-1.8.2-1.json"))
	edit := func(old, new string) string {
		t.Helper()
		if !strings.Contains(jq, old) {
			t.Fatalf("fixture has no %q", old)
		}
		return strings.Replace(jq, old, new, 1)
	}
	for name, tc := range map[string]struct{ repo, body string }{
		"another repository":            {"homebrew/core/yq", jq},
		"legacy ruby, another title":    {LegacyPortableRubyRepository, jq},
		"not json":                      {"homebrew/core/jq", "{"},
		"no version":                    {"homebrew/core/jq", edit(`"org.opencontainers.image.version": "1.8.2"`, `"x": ""`)},
		"index name of another version": {"homebrew/core/jq", edit(`"1.8.2-1"`, `"1.8.3-1"`)},
		"rebuild with a leading zero":   {"homebrew/core/jq", edit(`"1.8.2-1"`, `"1.8.2-01"`)},
		"rebuild zero":                  {"homebrew/core/jq", edit(`"1.8.2-1"`, `"1.8.2-0"`)},
		"short digest":                  {"homebrew/core/jq", edit(`d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab`, `d67a00`)},
		"uppercase digest":              {"homebrew/core/jq", edit(`d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab`, `D67A00E578F6684163660FED1ACCB56EF87B01651E37DEC737D362D09ECE9EAB`)},
		"bottle of another version":     {"homebrew/core/jq", edit(`"1.8.2.arm64_linux.1"`, `"1.8.1.arm64_linux.1"`)},
		"bottle without the rebuild":    {"homebrew/core/jq", edit(`"1.8.2.arm64_linux.1"`, `"1.8.2.arm64_linux"`)},
		"bottle tag listed twice":       {"homebrew/core/jq", edit(`"1.8.2.arm64_sequoia.1"`, `"1.8.2.arm64_linux.1"`)},
		"no bottles":                    {"homebrew/core/jq", `{"annotations":{"org.opencontainers.image.title":"jq","org.opencontainers.image.version":"1.8.2","org.opencontainers.image.ref.name":"1.8.2"},"manifests":[]}`},
	} {
		if _, err := ParseIndex(tc.repo, []byte(tc.body)); !errors.Is(err, ErrInvalidIndex) {
			t.Errorf("%s: err = %v, want ErrInvalidIndex", name, err)
		}
	}
}
