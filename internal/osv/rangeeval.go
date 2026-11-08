package osv

import (
	"slices"
	"strings"
)

// VersionComparator orders two version strings under one ecosystem's own
// versioning scheme — the missing piece Range's own doc and
// the OSV ingestion design §8 both flag as a separate,
// per-ecosystem concern from ingestion/storage. Compare returns
// -1/0/1 the same way strings.Compare does; err is non-nil when either
// version string doesn't parse under this scheme at all — a malformed
// OSV range boundary, or a cached version kurra never should have
// accepted.
type VersionComparator interface {
	Compare(a, b string) (int, error)
}

// comparators is the fixed set of ecosystems Affects can evaluate
// range-based advisories for — one VersionComparator per kurra
// ecosystem name (see KurraToOSV). npm is a deliberate omission: it has
// its own advisory system entirely bypassing OSV's Range shape (see
// internal/advisory). pypi is now covered too: registry.Artifact.Version
// is still never set on the wire for pypi (see that field's own doc),
// but enterprise/advisoryblock's Checker.Check resolves it
// out-of-band from the package file's own filename
// (fileversion.PyPI) before ever reaching here — the
// same posture npm's own tarball-path recovery
// (fileversion.NPM) already has, just feeding this
// OSV-backed path instead of npm's own advisory system. docker/helm/
// terraform have no OSV ecosystem of their own at all.
var comparators = map[string]VersionComparator{
	"cargo": semverComparator{},
	"go":    goModComparator{},
	"maven": mavenComparator{},
	"nuget": nugetComparator{},
	"pypi":  pypiComparator{},

	"rubygems": gemComparator{},
	"composer": composerComparator{},
	"apt":      dpkgComparator{},
	"apk":      apkComparator{},
	"rpm":      rpmComparator{},
	"homebrew": homebrewComparator{},
}

// StripEpochs is aff with the "N:" epoch dropped from every version it names,
// for a package whose own epoch is not known (a distro file name omits it).
// aff is not modified.
func StripEpochs(aff Affected) Affected {
	strip := func(v string) string {
		if e, rest, ok := strings.Cut(v, ":"); ok && e != "" && strings.Trim(e, "0123456789") == "" {
			return rest
		}
		return v
	}
	out := aff
	out.Versions = make([]string, len(aff.Versions))
	for i, v := range aff.Versions {
		out.Versions[i] = strip(v)
	}
	out.Ranges = make([]Range, len(aff.Ranges))
	for i, r := range aff.Ranges {
		r.Events = slices.Clone(r.Events)
		for j, ev := range r.Events {
			r.Events[j] = Event{
				Introduced: strip(ev.Introduced), Fixed: strip(ev.Fixed),
				LastAffected: strip(ev.LastAffected), Limit: strip(ev.Limit),
			}
		}
		out.Ranges[i] = r
	}
	return out
}

// AffectsIn is Affects for a distro package: osvEcosystem is the release the
// package is cached for, written as OSV writes it ("Debian:12"), and only an
// entry for that release applies. An entry for another release is a
// confident "not affected", not an undecided one. An empty osvEcosystem
// applies no release filter.
func AffectsIn(kurraEcosystem, osvEcosystem, version string, aff Affected) (affected bool, ok bool) {
	if osvEcosystem != "" && aff.Package.Ecosystem != osvEcosystem {
		return false, true
	}
	return Affects(kurraEcosystem, version, aff)
}

// Affects reports whether version — a real, resolved version string in
// kurraEcosystem's own scheme — falls inside aff's affected ranges/
// enumerated versions. ok is false when this can't be determined at
// all: no comparator wired for kurraEcosystem, every range present is a
// scheme Affects can't evaluate (a GIT-typed range, or a version string
// that fails to parse), or aff carries neither Versions nor Ranges. A
// caller must treat ok=false as "not checked," never as "not affected"
// — see vulnerabilitiesForDetail's own honesty posture on this exact
// distinction for npm.
//
// aff.Versions (OSV's exact-enumeration fast path) is checked first and
// needs no comparator at all — a plain string match settles it whenever
// the advisory used it (the OSV ingestion design §7).
// Ranges only run once no exact match already resolved it, and only for
// ranges of a type this package can evaluate.
func Affects(kurraEcosystem, version string, aff Affected) (affected bool, ok bool) {
	return AffectsWith(comparators[kurraEcosystem], version, aff)
}

// AffectsWith is Affects with the caller's own comparator, for a family
// none of this package's comparators orders (npm, Bitnami). A nil cmp
// evaluates aff.Versions only.
func AffectsWith(cmp VersionComparator, version string, aff Affected) (affected bool, ok bool) {
	if slices.Contains(aff.Versions, version) {
		return true, true
	}

	evaluatedAnyRange := false
	for _, r := range aff.Ranges {
		// GIT-typed ranges are commit-reachability, not a version
		// scheme any comparator here understands — an advisory that
		// also carries an ECOSYSTEM/SEMVER range for the same interval
		// (the common case) still gets evaluated via that other range;
		// skipping this one isn't a failure by itself.
		if r.Type == "GIT" || cmp == nil {
			continue
		}
		result, determined := rangeContains(cmp, version, r)
		if !determined {
			return false, false
		}
		evaluatedAnyRange = true
		if result {
			return true, true
		}
	}
	if evaluatedAnyRange {
		return false, true
	}
	// Neither Versions nor any evaluable Range — including the case
	// where Versions was non-empty but simply didn't match: an
	// enumerated list is a complete, authoritative answer on its own
	// (the OSV ingestion design §7), so a miss against it with no
	// Ranges present at all is a real, confident "not affected."
	if len(aff.Ranges) == 0 {
		return false, len(aff.Versions) > 0
	}
	return false, false
}

// FixedAt reports whether version is a release aff names as its fix: some
// evaluable range has a "fixed" event equal to version under kurraEcosystem's
// own ordering (so PyPI's 1.0 and 1.0.0 are the same release). ok is false
// when that can't be decided at all, which a caller treats as "not a fix":
// there is no comparator for the ecosystem, or no range of a type Affects
// understands. A "fixed" boundary that fails to parse is skipped, not fatal.
func FixedAt(kurraEcosystem, version string, aff Affected) (fixes bool, ok bool) {
	cmp, hasComparator := comparators[kurraEcosystem]
	if !hasComparator || version == "" {
		return false, false
	}
	evaluated := false
	for _, r := range aff.Ranges {
		if r.Type == "GIT" {
			continue
		}
		for _, ev := range r.Events {
			if ev.Fixed == "" {
				continue
			}
			c, err := cmp.Compare(version, ev.Fixed)
			if err != nil {
				continue
			}
			evaluated = true
			if c == 0 {
				return true, true
			}
		}
	}
	return false, evaluated
}

// rangeContains walks one Range's Events in order — required sorted
// ascending by version per OSV's own spec — tracking whether version
// falls inside the interval most recently opened by an "introduced"
// event and not yet closed by a later "fixed"/"last_affected"/"limit".
// Processing strictly in order (never returning early on a match)
// keeps this correct for multiple disjoint introduced/fixed pairs
// packed into one Range, since each event's own comparison only ever
// fires relative to its own cutoff.
func rangeContains(cmp VersionComparator, version string, r Range) (affected bool, ok bool) {
	for _, ev := range r.Events {
		switch {
		case ev.Introduced != "":
			// "0" is OSV's documented sentinel for "affected since the
			// beginning of time" — not every scheme parses the bare
			// string "0" as a real version, so it's never run through
			// cmp at all.
			if ev.Introduced == "0" {
				affected = true
				break
			}
			c, err := cmp.Compare(version, ev.Introduced)
			if err != nil {
				return false, false
			}
			if c >= 0 {
				affected = true
			}
		case ev.Fixed != "":
			c, err := cmp.Compare(version, ev.Fixed)
			if err != nil {
				return false, false
			}
			if c >= 0 {
				affected = false
			}
		case ev.LastAffected != "":
			c, err := cmp.Compare(version, ev.LastAffected)
			if err != nil {
				return false, false
			}
			if c > 0 {
				affected = false
			}
		case ev.Limit != "":
			c, err := cmp.Compare(version, ev.Limit)
			if err != nil {
				return false, false
			}
			if c >= 0 {
				affected = false
			}
		}
	}
	return affected, true
}
