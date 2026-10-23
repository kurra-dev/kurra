package osv_test

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The OSV family mapping and the indexed set are derived from the ecosystem
// descriptors; the comparators are written by hand in this package. These
// checks keep them in step, in both directions, so a new ecosystem fails here
// rather than reading as "no known advisories".

// An OSV family maps to an ecosystem kurra has, and that ecosystem can be
// evaluated: it has a version comparator, or it is npm, whose advisories do
// not come from OSV.
func TestOSVTables_MappedEcosystemsAreKnownAndEvaluable(t *testing.T) {
	comparators := osv.ComparatorEcosystems()
	for _, eco := range osv.MappedEcosystems() {
		if _, ok := ecosystem.Parse(eco); !ok {
			t.Errorf("an OSV family maps to %q, which is not a registries.Ecosystems entry", eco)
		}
		if eco != string(registries.NPM) && !slices.Contains(comparators, eco) {
			t.Errorf("an OSV family maps to %q, which has no version comparator", eco)
		}
	}
}

// Every comparator belongs to a real ecosystem that an OSV family maps to; one
// that nothing maps to can never be reached.
func TestOSVTables_ComparatorsAreKnownAndReachable(t *testing.T) {
	mapped := osv.MappedEcosystems()
	for _, eco := range osv.ComparatorEcosystems() {
		if _, ok := ecosystem.Parse(eco); !ok {
			t.Errorf("a comparator is keyed by %q, which is not a registries.Ecosystems entry", eco)
		}
		if !slices.Contains(mapped, eco) {
			t.Errorf("the comparator for %q is unreachable: no OSV family maps to it", eco)
		}
	}
}

// The ecosystems the OSV index matches cached versions for are exactly those
// the range evaluator can compare.
func TestOSVTables_IndexedEcosystemsAreTheComparators(t *testing.T) {
	indexed := slices.Sorted(slices.Values(advisory.OSVIndexedEcosystems))
	if got := osv.ComparatorEcosystems(); !slices.Equal(indexed, got) {
		t.Errorf("advisory.OSVIndexedEcosystems = %v, but the comparators are %v", indexed, got)
	}
}

// An ecosystem with an OSV family is either indexed or npm; a new family would
// otherwise ingest advisories that nothing ever matches.
func TestOSVTables_EveryEcosystemWithAFamilyIsIndexedOrNPM(t *testing.T) {
	for _, eco := range ecosystem.Names() {
		if len(osv.OSVFamilies(eco)) == 0 {
			continue
		}
		if eco != string(registries.NPM) && !slices.Contains(advisory.OSVIndexedEcosystems, eco) {
			t.Errorf("%s has OSV families %v but is not in advisory.OSVIndexedEcosystems", eco, osv.OSVFamilies(eco))
		}
	}
}

// Every indexed ecosystem has a family to sync, or the indexer would skip it
// forever.
func TestOSVTables_EveryIndexedEcosystemHasAFamily(t *testing.T) {
	for _, eco := range advisory.OSVIndexedEcosystems {
		if len(osv.OSVFamilies(eco)) == 0 {
			t.Errorf("%s is in advisory.OSVIndexedEcosystems but no OSV family maps to it", eco)
		}
	}
}
