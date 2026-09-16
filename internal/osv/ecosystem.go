package osv

import "strings"

// osvToKurra maps OSV's own ecosystem strings to kurra's
// registry.Adapter names (internal/registry) — only entries kurra
// actually has an adapter for. An OSV ecosystem absent from this map
// (Alpine, Debian, Packagist, Hex, Pub, ...) still ingests fine — see
// NormalizeEcosystem — it just never resolves to a kurra_ecosystem, so
// nothing downstream needs a case for "unknown ecosystem" to fail on.
//
// Not internal/registry.Adapter names imported directly: internal/osv
// must not depend on internal/registry (this package predates any
// concept of a live pull-through request), so these are plain string
// literals kept in sync by hand — the same posture
// advisory.EcosystemNPM's own "npm" literal already has.
var osvToKurra = map[string]string{
	"npm":       "npm",
	"PyPI":      "pypi",
	"Go":        "go",
	"crates.io": "cargo",
	"Maven":     "maven",
	"NuGet":     "nuget",
}

// NormalizeEcosystem splits raw (an OSV affected[].package.ecosystem
// value, e.g. "npm", "Alpine:v3.17", "Debian:11") into its base family
// and release qualifier, and resolves the base family to kurra's own
// adapter name where one exists.
//
// Two distinct problems, both handled here: OSV's ecosystem strings
// don't match kurra's casing ("PyPI" vs "pypi", "Go" vs "go", "crates.io"
// vs "cargo"), and some OSV ecosystems encode a distro release after a
// colon (the advisory is specific to that release, not the family as a
// whole) — a raw match against osvToKurra would treat
// "Alpine:v3.17" as a fourth, never-matching literal ecosystem name
// instead of recognizing the "Alpine" family. release is "" for
// ecosystems that don't carry a qualifier. kurraEcosystem is "" when
// base has no entry in osvToKurra.
func NormalizeEcosystem(raw string) (base, release, kurraEcosystem string) {
	base, release, _ = strings.Cut(raw, ":")
	return base, release, osvToKurra[base]
}
