package osv

import "slices"

// ComparatorEcosystems is the kurra ecosystem of every entry of comparators,
// sorted.
func ComparatorEcosystems() []string {
	out := make([]string, 0, len(comparators))
	for eco := range comparators {
		out = append(out, eco)
	}
	slices.Sort(out)
	return out
}

// MappedEcosystems is the kurra ecosystem of every osvToKurra entry (each
// once), sorted.
func MappedEcosystems() []string {
	seen := make(map[string]bool, len(osvToKurra))
	for _, eco := range osvToKurra {
		seen[eco] = true
	}
	out := make([]string, 0, len(seen))
	for eco := range seen {
		out = append(out, eco)
	}
	slices.Sort(out)
	return out
}
