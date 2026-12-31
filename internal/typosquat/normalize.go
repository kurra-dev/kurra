package typosquat

import (
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/gomodpath"
)

var (
	pypiSeparators = regexp.MustCompile(`[-_.]+`)
	goMajorSuffix  = regexp.MustCompile(`/v[0-9]+$`)
	// homebrewVersioned is a versioned formula's suffix: python@3.13.
	homebrewVersioned = regexp.MustCompile(`@[0-9][0-9.]*$`)
)

// dockerHubHosts are the names Docker Hub is reached by; an image reference
// that starts with one is the same image as without it.
var dockerHubHosts = []string{"docker.io/", "index.docker.io/", "registry-1.docker.io/"}

// Normalize is the form of a package name that every spelling of the same
// package shares in ecosystem, so that a name is compared with the popular names
// by what the registry treats as one name, not by how it happens to be written:
//
//   - pypi: PEP 503, so "Typing_Extensions" and "typing.extensions" are
//     "typing-extensions".
//   - cargo: crates.io treats "-" and "_" as one, so "serde_json" is "serde-json".
//   - go: the proxy's case-escaped spelling is unescaped first, so
//     "github.com/!burnt!sushi/toml" is "github.com/burntsushi/toml".
//   - go: a module's major version suffix is not part of its name.
//   - docker: Docker Hub's host and its implicit "library/" namespace are not,
//     so "docker.io/library/nginx" is "nginx".
//   - terraform: the "providers/" or "modules/" a request path starts with is
//     not part of the name, which is "namespace/name" (a module adds
//     "/system").
//   - homebrew: a versioned formula is the formula it versions, so
//     "python@3.13" is "python", and a new "python@3.14" is not taken for an
//     imitation of it.
//
// Every ecosystem's names are compared without regard to case. A scoped npm
// name ("@types/node") and a Maven "groupId:artifactId" are compared whole.
func Normalize(ecosystem, name string) string {
	if ecosystem == "go" {
		// The proxy's case-escaped spelling ("!azure") is the same module
		// as its real path; unescape before the case is folded.
		name = gomodpath.Canonical(strings.TrimSpace(name))
	}
	n := strings.ToLower(strings.TrimSpace(name))
	switch ecosystem {
	case "pypi":
		return pypiSeparators.ReplaceAllString(n, "-")
	case "cargo":
		return strings.ReplaceAll(n, "_", "-")
	case "go":
		return goMajorSuffix.ReplaceAllString(n, "")
	case "homebrew":
		return homebrewVersioned.ReplaceAllString(n, "")
	case "docker":
		for _, host := range dockerHubHosts {
			if rest, ok := strings.CutPrefix(n, host); ok {
				n = rest
				break
			}
		}
		return strings.TrimPrefix(n, "library/")
	case "terraform":
		for _, kind := range []string{"providers/", "modules/"} {
			if rest, ok := strings.CutPrefix(n, kind); ok {
				return rest
			}
		}
	}
	return n
}
