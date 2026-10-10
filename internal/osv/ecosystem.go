package osv

import (
	"slices"
	"strings"
)

// osvToKurra maps OSV's own ecosystem strings to kurra's
// registry.Adapter names (internal/registry) — only entries kurra
// actually has an adapter for. An OSV ecosystem absent from this map
// (Alpine, Debian, Hex, Pub, ...) still ingests fine — see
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
	"RubyGems":  "rubygems",
	"Packagist": "composer",
	// Debian's archive covers every release (Debian:11, Debian:12, ...); its
	// records name the source package.
	"Debian": "apt",
	// Alpine's records name the origin (source) package, one entry per branch
	// (Alpine:v3.20).
	"Alpine": "apk",
	// RESF's Rocky Linux and AlmaLinux publish the same record shape: one
	// entry per source package and major release (Rocky Linux:9), with
	// epoch:version-release fixes.
	"Rocky Linux": "rpm",
	"AlmaLinux":   "rpm",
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

// kurraToOSV is osvToKurra's reverse, each kurra ecosystem's OSV families
// sorted — built once at package init since it's a fixed, small map. Most
// kurra ecosystems have one OSV family; rpm has several (one per distro).
var kurraToOSV = func() map[string][]string {
	m := make(map[string][]string, len(osvToKurra))
	for osvEco, kurraEco := range osvToKurra {
		m[kurraEco] = append(m[kurraEco], osvEco)
	}
	for _, families := range m {
		slices.Sort(families)
	}
	return m
}()

// OSVFamilies resolves kurraEcosystem to every OSV ecosystem family that maps
// to it, sorted: rpm has one per distro (Rocky Linux, AlmaLinux). Empty for an
// ecosystem OSV has no mapping for.
func OSVFamilies(kurraEcosystem string) []string {
	return slices.Clone(kurraToOSV[kurraEcosystem])
}

// SyncEcosystems returns the OSV ecosystem names proactive sync supports,
// sorted: the ecosystems kurra has an adapter for.
func SyncEcosystems() []string {
	out := make([]string, 0, len(osvToKurra))
	for osvEco := range osvToKurra {
		out = append(out, osvEco)
	}
	slices.Sort(out)
	return out
}

// KurraToOSV resolves kurraEcosystem (kurra's own adapter name, e.g.
// "cargo") to the OSV ecosystem string GetSyncState/SetSyncState key
// their bookkeeping by (e.g. "crates.io") — the lookup direction a
// consumer (internal/api's vulnerabilitiesForDetail) needs to check
// whether an ecosystem has actually been synced before trusting
// FindAffecting's silence as "no known advisories" rather than "never
// checked." ok is false for an ecosystem OSV has no mapping for at all
// (npm has its own separate advisory system and never calls this; docker/
// helm/terraform have no OSV ecosystem of their own).
//
// For an ecosystem with more than one OSV family (rpm) this is the first, so a
// caller that has the package's release should use that release's family
// instead, and one that needs them all should use OSVFamilies.
func KurraToOSV(kurraEcosystem string) (osvEcosystem string, ok bool) {
	families := kurraToOSV[kurraEcosystem]
	if len(families) == 0 {
		return "", false
	}
	return families[0], true
}
