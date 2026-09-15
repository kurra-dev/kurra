package advisory

import "regexp"

// exactVersionPattern matches a plain X.Y.Z semver, optionally with a
// prerelease/build-metadata suffix directly attached (no surrounding
// whitespace) — the shape a real npm client sends for every package in
// an advisories/bulk request body. Verified live against a real npm 11
// install+audit (see the package's git history / final task summary) and
// against @npmcli/arborist's own prepareBulkData, which always sends
// node.version — the tree's resolved exact install version, collected
// into a per-package Set, never a range.
//
// Anything containing a range operator (^ ~ > < = * x), a comparator
// separator ("||"), a hyphen used as a range separator (which always has
// whitespace around it, e.g. "1.0.0 - 2.0.0" — as opposed to a hyphen
// directly joining a prerelease tag, e.g. "1.0.0-beta.1", which IS a
// single exact version and matches here), or any other character outside
// this pattern fails to match and is treated as an unresolved range/
// specifier — see IsExactVersion.
var exactVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// IsExactVersion reports whether v is a single resolved semver version —
// not a range, wildcard, or comparator expression — per
// exactVersionPattern's doc. Only an exact version is safe to cache-key
// Store on; anything else must be treated as passthrough (see Resolver.
// Resolve's doc).
func IsExactVersion(v string) bool {
	return exactVersionPattern.MatchString(v)
}
