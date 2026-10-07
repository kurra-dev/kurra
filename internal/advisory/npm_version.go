package advisory

import "strings"

// npmTarballSuffix is the fixed suffix every npm tarball path (registry.
// Artifact.Path) ends with — see registry/npm.Adapter.fetch's URL
// construction for the real wire shape this reverses.
const npmTarballSuffix = ".tgz"

// VersionFromNPMTarballPath recovers the exact version an npm tarball
// path (registry.Artifact.Path, e.g. "left-pad-1.3.0.tgz" or, for a
// scoped package "@babel/core", "core-1.2.3.tgz" — npm's own tarball-
// naming convention strips the scope segment) encodes, given the
// package's own name.
//
// npm never sets registry.Artifact.Version on the wire (see that field's
// own doc): the version lives only in the tarball filename. The catalog
// fills a row's version in from the path when it records it, but anything
// holding just an artifact or path has to recover the version here.
//
// Returns ok=false for anything that doesn't match the expected
// "<unscoped-name>-<version>.tgz" shape (e.g. path is empty — a
// metadata-fetch checkpoint has no specific version at all).
//
// enterprise/advisoryquarantine's own versionFromTarballPath delegates
// here rather than keeping a second copy — this package (OSS-tier) is
// where every non-enterprise caller of the same logic already lives.
func VersionFromNPMTarballPath(name, path string) (version string, ok bool) {
	base, hasSuffix := strings.CutSuffix(path, npmTarballSuffix)
	if !hasSuffix || base == "" {
		return "", false
	}

	// A scoped package's tarball filename drops the scope segment
	// entirely (npm's own convention, not kurra's) — "@babel/core"'s
	// tarball is "core-<version>.tgz", not "@babel/core-<version>.tgz".
	unscopedName := name
	if _, rest, found := strings.Cut(name, "/"); found {
		unscopedName = rest
	}

	prefix := unscopedName + "-"
	version, hasPrefix := strings.CutPrefix(base, prefix)
	if !hasPrefix || version == "" {
		return "", false
	}
	return version, true
}
