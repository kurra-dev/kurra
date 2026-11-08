package osv

import (
	"cmp"
	"slices"
)

// PackageKey is a package an affected entry names, in the form a lookup
// matches it: Family is the OSV ecosystem without its release ("Debian"),
// Release what follows the first colon ("12", "22.04:LTS", "" for none),
// LookupName the name as LookupName normalizes it.
type PackageKey struct {
	Family     string
	Release    string
	LookupName string
}

// KeysOf is the distinct packages the affected entries of vs name, sorted.
// A withdrawn record's entries are included: its withdrawal changes what
// those packages are affected by.
func KeysOf(vs []Vulnerability) []PackageKey {
	seen := map[PackageKey]bool{}
	var keys []PackageKey
	for _, v := range vs {
		for _, a := range v.Affected {
			family, release, kurra := NormalizeEcosystem(a.Package.Ecosystem)
			k := PackageKey{Family: family, Release: release, LookupName: LookupName(kurra, a.Package.Name)}
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	slices.SortFunc(keys, func(a, b PackageKey) int {
		return cmp.Or(cmp.Compare(a.Family, b.Family), cmp.Compare(a.Release, b.Release), cmp.Compare(a.LookupName, b.LookupName))
	})
	return keys
}
