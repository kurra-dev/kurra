package advisory

import "strings"

var distroEcosystems = map[string]bool{"apt": true}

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
