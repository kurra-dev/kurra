package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// namesAsked records the artifacts a reputation check was asked about.
type namesAsked struct{ seen []registry.Artifact }

func (n *namesAsked) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	n.seen = append(n.seen, art)
	return policy.Verdict{Decision: policy.Allow}, nil
}

// names are the package names the check was asked about.
func (n *namesAsked) names() []string {
	out := make([]string, 0, len(n.seen))
	for _, a := range n.seen {
		out = append(out, a.Name)
	}
	return out
}

func (n *namesAsked) onlyNamed(t *testing.T, want string) {
	t.Helper()
	if len(n.seen) == 0 {
		t.Fatal("the reputation check was never asked")
	}
	for _, a := range n.seen {
		if a.Name != want {
			t.Errorf("the reputation check was asked about %q (path %q), want %q: a check with no name judges nothing", a.Name, a.Path, want)
		}
	}
}

// The reputation check judges a package by its name, so a Composer request
// reaches it with one: the package page, and a dist by reference or by token.
func TestComposerMirror_ReputationIsAskedAboutThePackage(t *testing.T) {
	env := newComposerMirrorEnv(t)
	asked := &namesAsked{}
	env.deps.Gateway.Reputation = asked

	page := env.get("/composer/mirror-a/p2/psr/log.json")
	if page.Code != http.StatusOK {
		t.Fatalf("p2: status = %d", page.Code)
	}
	asked.onlyNamed(t, "psr/log")

	asked.seen = nil
	urls := composerDistURLs(t, page.Body.Bytes(), "psr/log")
	if len(urls) == 0 {
		t.Fatal("no dist urls")
	}
	if rec := env.get(pathOnly(t, urls[0])); rec.Code != http.StatusOK {
		t.Fatalf("dist: status = %d", rec.Code)
	}
	asked.onlyNamed(t, "psr/log")
}

// A Maven package's page is judged under the package's name as well as its
// files are.
func TestMavenMirror_ReputationIsAskedAboutThePackageOfItsMetadata(t *testing.T) {
	env := newMavenMirrorEnv(t)
	asked := &namesAsked{}
	env.deps.Gateway.Reputation = asked

	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK {
		t.Fatalf("metadata: status = %d", rec.Code)
	}
	asked.onlyNamed(t, "org.acme:lib")
}

func TestMavenMetadataName(t *testing.T) {
	for path, want := range map[string]string{
		"org/acme/lib/maven-metadata.xml":                         "org.acme:lib",
		"org/acme/lib/maven-metadata.xml.sha1":                    "org.acme:lib",
		"org/acme/lib/maven-metadata.xml.asc":                     "org.acme:lib",
		"com/example/deep/group/art/maven-metadata.xml":           "com.example.deep.group:art",
		"org/acme/lib/1.0-SNAPSHOT/maven-metadata.xml":            "org.acme:lib",
		"org/acme/lib/1.0-SNAPSHOT/maven-metadata.xml.md5":        "org.acme:lib",
		"g/a/maven-metadata.xml":                                  "g:a",
		"maven-metadata.xml":                                      "",
		"onlygroup/maven-metadata.xml":                            "",
		"org/acme/lib/1.0/lib-1.0.jar":                            "",
		"org/acme/lib/maven-metadata.xml.bak/lib-1.0.pom":         "",
		"org/acme/lib/not-maven-metadata.xml":                     "",
		"org/acme/lib/1.0-SNAPSHOT/lib-1.0-20240101.000000-1.jar": "",
	} {
		if got := mavenMetadataName(path); got != want {
			t.Errorf("mavenMetadataName(%q) = %q, want %q", path, got, want)
		}
	}
}
