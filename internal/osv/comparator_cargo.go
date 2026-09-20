package osv

import "github.com/Masterminds/semver/v3"

// semverComparator wraps Masterminds/semver for cargo — crates.io
// enforces real SemVer 2.0.0 for every published version, with no
// ecosystem-specific quirks the way pypi/maven/nuget's own schemes
// have, so there's nothing bespoke to write here.
type semverComparator struct{}

func (semverComparator) Compare(a, b string) (int, error) {
	va, err := semver.NewVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := semver.NewVersion(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}
