package advisory

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/osv"
)

// The indexer visits the ecosystems, and joins their errors, in this order.
func TestOSVIndexedEcosystems(t *testing.T) {
	want := []string{"apk", "apt", "cargo", "composer", "go", "homebrew", "maven", "nuget", "pypi", "rpm", "rubygems"}
	if !slices.Equal(OSVIndexedEcosystems, want) {
		t.Errorf("OSVIndexedEcosystems = %v, want %v", OSVIndexedEcosystems, want)
	}
}

func TestOSVIndexedEcosystemsHaveOSVFamilies(t *testing.T) {
	for _, eco := range OSVIndexedEcosystems {
		if len(osv.OSVFamilies(eco)) == 0 {
			t.Errorf("%s is indexed but has no OSV family", eco)
		}
	}
	if slices.Contains(OSVIndexedEcosystems, EcosystemNPM) {
		t.Errorf("%s is indexed, but its advisories do not come from OSV", EcosystemNPM)
	}
}
