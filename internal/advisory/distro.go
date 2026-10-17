package advisory

import (
	"regexp"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/osv"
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

// HasEpoch reports whether a distro version carries an "N:" epoch, so was read
// from the package itself rather than from its file name.
func HasEpoch(version string) bool {
	e, _, ok := strings.Cut(version, ":")
	return ok && e != "" && strings.Trim(e, "0123456789") == ""
}

// VerdictVersion is the version a distro package's block verdict is keyed by:
// the version without its epoch. A pull sees only the file name, which has
// none, while the sweep reads the package itself, so both agree on this key.
// Other ecosystems are unchanged.
func VerdictVersion(ecosystem, version string) string {
	if ecosystem != "apt" && ecosystem != "rpm" {
		return version
	}
	if HasEpoch(version) {
		_, rest, _ := strings.Cut(version, ":")
		return rest
	}
	return version
}

// AffectsDistro reports whether a cached distro package at version falls in
// aff, for the release it is cached for. A version with an epoch is compared
// exactly. One without may simply not have been shown its epoch (a pull sees
// the file name), so it is compared with epochs dropped from the advisory too:
// it is never ahead of or behind a fix on an epoch it could not have seen.
//
// An rpm advisory that names no epoch at all (SUSE's never do) says nothing
// about it, so the package's own epoch is dropped too: left in, a package with
// an epoch would be newer than every fix and never read as vulnerable.
func AffectsDistro(ecosystem, release, version string, aff osv.Affected) (affected bool, ok bool) {
	switch {
	case ecosystem != "apt" && ecosystem != "rpm":
	case !HasEpoch(version):
		aff = osv.StripEpochs(aff)
	case ecosystem == "rpm" && !namesEpoch(aff):
		version = VerdictVersion(ecosystem, version)
	}
	return osv.AffectsIn(ecosystem, release, version, aff)
}

// namesEpoch reports whether aff gives an epoch on any version it names.
func namesEpoch(aff osv.Affected) bool {
	if slices.ContainsFunc(aff.Versions, HasEpoch) {
		return true
	}
	for _, r := range aff.Ranges {
		for _, ev := range r.Events {
			if slices.ContainsFunc([]string{ev.Introduced, ev.Fixed, ev.LastAffected, ev.Limit}, HasEpoch) {
				return true
			}
		}
	}
	return false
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
