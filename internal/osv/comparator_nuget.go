package osv

import (
	"fmt"
	"strconv"
	"strings"
)

// nugetComparator implements NuGet's own version ordering:
// Major.Minor.Patch[.Revision] with an optional "-prerelease" label —
// nuget.org accepts both the legacy 4-segment System.Version shape and
// SemVer 2.0.0's 3-segment shape, so this always pads to 4 numeric
// segments (a missing Revision compares as 0, matching NuGet's own
// NuGetVersion.CompareTo) rather than modeling them as two separate
// formats. Prerelease ordering is a plain string compare, not full
// SemVer 2.0.0 dot-identifier precedence (numeric-vs-alphanumeric
// identifier comparison, identifier count) — good enough for bucketing
// real-world advisories against a real cached version, same "best-
// effort, not a source of truth" posture as this repo's own
// parsePyPIFilename (web/src/app/screens/package-detail/format.ts).
type nugetComparator struct{}

func (nugetComparator) Compare(a, b string) (int, error) {
	na, pa, err := parseNuGetVersion(a)
	if err != nil {
		return 0, err
	}
	nb, pb, err := parseNuGetVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range na {
		if na[i] != nb[i] {
			if na[i] < nb[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	switch {
	case pa == "" && pb == "":
		return 0, nil
	case pa == "":
		// A release (no prerelease label) always outranks any
		// prerelease of the same numeric version.
		return 1, nil
	case pb == "":
		return -1, nil
	default:
		return strings.Compare(pa, pb), nil
	}
}

func parseNuGetVersion(v string) (segments [4]int, prerelease string, err error) {
	core, pre, _ := strings.Cut(v, "-")
	// Build metadata ("+...") never affects ordering, in NuGet same as
	// SemVer 2.0.0.
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return segments, "", fmt.Errorf("invalid nuget version %q", v)
	}
	for i, p := range parts {
		n, convErr := strconv.Atoi(p)
		if convErr != nil {
			return segments, "", fmt.Errorf("invalid nuget version segment %q in %q", p, v)
		}
		segments[i] = n
	}
	return segments, pre, nil
}
