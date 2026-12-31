package typosquat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxListSize is the most names a shipped list holds.
const maxListSize = 5000

// Each shipped list is a well-formed list of distinct names within the size cap,
// and has the header that says where it came from.
func TestEmbeddedSeed_ListsAreWellFormed(t *testing.T) {
	files, err := filepath.Glob("data/*_top.txt")
	if err != nil || len(files) == 0 {
		t.Fatalf("no lists found: %v", err)
	}
	seed := LoadEmbeddedSeed()
	for _, file := range files {
		ecosystem := strings.TrimSuffix(filepath.Base(file), "_top.txt")
		t.Run(ecosystem, func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(raw), "#") {
				t.Error("the list has no header saying what it is")
			}
			names := seed[ecosystem]
			if len(names) == 0 || len(names) > maxListSize {
				t.Fatalf("%d names, want 1 to %d", len(names), maxListSize)
			}
			seen := map[string]string{}
			for _, name := range names {
				if strings.ContainsAny(name, " \t") {
					t.Errorf("%q contains whitespace", name)
				}
				key := Normalize(ecosystem, name)
				if key == "" {
					t.Errorf("%q normalizes to nothing", name)
				}
				if prev, dup := seen[key]; dup {
					t.Errorf("%q repeats %q", name, prev)
				}
				seen[key] = name
			}
		})
	}
}

// Against each generated list, a lookalike of one of its most popular names is
// flagged and the popular names themselves are clean, in the form the mirror
// handler passes them.
func TestEmbeddedSeed_CatchesALookalikeOfAPopularNameInEveryEcosystem(t *testing.T) {
	det := NewDetector(NewPopularityIndex(LoadEmbeddedSeed()))
	for _, tc := range []struct{ ecosystem, popular, lookalike string }{
		{"cargo", "tokio", "tokioo"},
		{"cargo", "serde_json", "serde_jsno"},
		{"composer", "symfony/console", "symfony/consol"},
		{"nuget", "Newtonsoft.Json", "Newtonsoft.Jsno"},
		{"docker", "nginx", "docker.io/library/ngnix"},
		{"helm", "cert-manager", "cert-manger"},
		{"terraform", "hashicorp/random", "providers/hashicrop/random"},
		{"npm", "react", "raect"},
		{"pypi", "requests", "reqeusts"},
		{"rubygems", "rails", "rials"},
		{"maven", "org.springframework.boot:spring-boot-starter-web", "org.springframwork.boot:spring-boot-starter-web"},
		{"go", "github.com/stretchr/testify", "github.com/strechr/testify"},
		// Well known names the rankings put far down are pinned to the head of
		// their list, so they are still what a lookalike is matched against.
		{"npm", "jquery", "jqeury"},
		{"npm", "webpack", "webpak"},
		{"npm", "moment", "momnet"},
		{"pypi", "tensorflow", "tensorflw"},
		{"pypi", "django", "djnago"},
	} {
		t.Run(tc.ecosystem, func(t *testing.T) {
			if !det.Index.Contains(tc.ecosystem, tc.popular) {
				t.Fatalf("%q is not on the %s list", tc.popular, tc.ecosystem)
			}
			if res, err := det.Detect(context.Background(), tc.ecosystem, tc.popular); err != nil || res.Score != 0 {
				t.Errorf("%q: %+v, %v, want it clean", tc.popular, res, err)
			}
			res, err := det.Detect(context.Background(), tc.ecosystem, tc.lookalike)
			if err != nil {
				t.Fatal(err)
			}
			if Classify(res.Score) == 0 || res.Candidate != Normalize(tc.ecosystem, tc.popular) {
				t.Errorf("%q: %+v, want it flagged as a copy of %q", tc.lookalike, res, tc.popular)
			}
		})
	}
}
