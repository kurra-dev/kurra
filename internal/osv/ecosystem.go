package osv

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// osvToKurra maps OSV's own ecosystem strings to kurra's ecosystem names —
// only entries kurra actually has an adapter for. An OSV ecosystem absent
// from this map (Hex, Pub, Red Hat, ...) still ingests fine — see
// NormalizeEcosystem — it just never resolves to a kurra_ecosystem, so
// nothing downstream needs a case for "unknown ecosystem" to fail on.
//
// It is derived from each ecosystem's descriptor (internal/ecosystem), which
// holds the per-family notes. internal/osv must not depend on
// internal/registry (this package predates any concept of a live
// pull-through request); internal/ecosystem is a leaf, so it may.
//
// Red Hat ("Red Hat:enterprise_linux:9::appstream") is left unmapped, as
// its records cannot be evaluated correctly:
//   - they name binary packages (openssl-libs), while a distro package is
//     looked up by its source package (openssl), so most of a source's
//     packages would find nothing and read as clean;
//   - each advisory gives one fix with nothing to say which module stream
//     or minor release it belongs to. ruby in the 9 AppStream is fixed at
//     0:3.0.7-165.el9_5, 0:3.1.7-146.module+el9.5.0+... and
//     0:3.3.10-5.module+el9.7.0+... by three advisories, so a package
//     already patched in its own stream reads as older than another
//     stream's fix, and is reported as vulnerable.
//
// kurraToOSV is its reverse, each kurra ecosystem's OSV families sorted.
// Most kurra ecosystems have one OSV family; rpm has several (one per distro).
var osvToKurra, kurraToOSV = invertFamilies(ecosystem.Descriptors())

// invertFamilies builds both lookup tables from the descriptors. It panics
// when an OSV family is listed twice, under one ecosystem or two: the
// mapping would be ambiguous.
func invertFamilies(descriptors []ecosystem.Descriptor) (toKurra map[string]string, toOSV map[string][]string) {
	toKurra = map[string]string{}
	toOSV = map[string][]string{}
	for _, d := range descriptors {
		kurra := string(d.ID)
		for _, family := range d.OSVFamilies {
			if prev, dup := toKurra[family]; dup {
				panic(fmt.Sprintf("osv: family %q is mapped to both %s and %s", family, prev, kurra))
			}
			toKurra[family] = kurra
			toOSV[kurra] = append(toOSV[kurra], family)
		}
	}
	for _, families := range toOSV {
		slices.Sort(families)
	}
	return toKurra, toOSV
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

// OSVFamilies resolves kurraEcosystem to every OSV ecosystem family that maps
// to it, sorted: apt has Debian and Ubuntu, rpm one per distro (AlmaLinux,
// Rocky Linux, SUSE, openSUSE). Empty for an ecosystem OSV has no mapping for.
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
// For an ecosystem with more than one OSV family (apt, rpm) this is the first, so a
// caller that has the package's release should use that release's family
// instead, and one that needs them all should use OSVFamilies.
func KurraToOSV(kurraEcosystem string) (osvEcosystem string, ok bool) {
	families := kurraToOSV[kurraEcosystem]
	if len(families) == 0 {
		return "", false
	}
	return families[0], true
}
