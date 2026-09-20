package osv

import (
	"fmt"

	"golang.org/x/mod/semver"
)

// goModComparator compares Go module versions via the same canonical
// algorithm the go command itself uses (golang.org/x/mod/semver) —
// handles pseudo-versions and "+incompatible" the way any other
// semver-shaped comparator here can't.
type goModComparator struct{}

func (goModComparator) Compare(a, b string) (int, error) {
	ca, cb := canonicalGoVersion(a), canonicalGoVersion(b)
	if !semver.IsValid(ca) {
		return 0, fmt.Errorf("invalid go module version %q", a)
	}
	if !semver.IsValid(cb) {
		return 0, fmt.Errorf("invalid go module version %q", b)
	}
	return semver.Compare(ca, cb), nil
}

// canonicalGoVersion adds the "v" prefix golang.org/x/mod/semver
// requires when a version string arrives without one — both kurra's
// own cached module versions and OSV's own Go-ecosystem range
// boundaries are observed in the wild without it despite the go
// command's own convention of always carrying one.
func canonicalGoVersion(v string) string {
	if v != "" && v[0] != 'v' {
		return "v" + v
	}
	return v
}
