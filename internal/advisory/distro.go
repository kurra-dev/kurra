package advisory

import (
	"regexp"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
)

var distroEcosystems = map[string]bool{"apt": true, "apk": true, "rpm": true}

// IsDistro reports whether ecosystem is a distro's: its advisories are filed
// against a source package, for one release, so a cached package is matched
// by both rather than by its own name alone.
func IsDistro(ecosystem string) bool { return distroEcosystems[ecosystem] }

// SourceName is the package name a distro files advisories for a cached binary
// package under: the source package its file states, else (for a package
// cached before that was recorded) the pool directory a Debian archive keeps
// it in, else the package's own name.
func SourceName(ecosystem, name, sourceName, path string) string {
	if sourceName != "" {
		return sourceName
	}
	if ecosystem == "apt" {
		// pool/<component>/<prefix>/<source>/<file>
		if segs := strings.Split(path, "/"); len(segs) == 5 && segs[0] == "pool" {
			return segs[3]
		}
	}
	return name
}

var alpineBranch = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}$`)

// Release is the OSV release a cached package belongs to ("Debian:12",
// "Alpine:v3.20"), or "" when it cannot be told. mirrorRelease is the release
// its mirror declares, which is how a Debian archive says it, since a pool
// path names no suite. An Alpine mirror serves several branches, so the branch
// in the path says it; edge and latest-stable have no OSV release.
func Release(ecosystem, mirrorRelease, path string) string {
	switch ecosystem {
	case "apt", "rpm":
		return mirrorRelease
	case "apk":
		if branch, _, _ := strings.Cut(path, "/"); alpineBranch.MatchString(branch) {
			return "Alpine:" + branch
		}
	}
	return ""
}

// Releases are the OSV releases a distro version is cached for, across the
// mirrors and branches that cache it.
func Releases(ecosystem string, v catalog.DistroVersion) []string {
	var out []string
	add := func(r string) {
		if r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if ecosystem != "apk" {
		for _, r := range v.Releases {
			add(r)
		}
		return out
	}
	for _, head := range v.PathHeads {
		add(Release(ecosystem, "", head+"/"))
	}
	return out
}
