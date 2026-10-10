package api

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// listingFilterCoverage says, for every ecosystem, whether its package listings
// leave out versions a download would refuse, and why not where they do not. A
// resolver that is shown a refused version picks it and fails at download, so
// every ecosystem has to have decided. Adding one without an entry fails
// TestListingFilterCoverage_EveryEcosystemDecided.
//
// An empty reason means the listing is filtered, with a test of its own.
var listingFilterCoverage = map[string]string{
	registries.NPM:       "",
	registries.PyPI:      "",
	registries.Maven:     "",
	registries.NuGet:     "",
	registries.Go:        "",
	registries.Cargo:     "",
	registries.RubyGems:  "",
	registries.Composer:  "",
	registries.Terraform: "",
	registries.Helm:      "",

	registries.Apt: "the package index is covered by a signed Release file; changing it breaks the client's verification, " +
		"so a refused package is refused at download",
	registries.RPM: "repomd.xml and its metadata are signed and checksummed; changing them breaks the client's verification, " +
		"so a refused package is refused at download",
	registries.Apk: "the APKINDEX is signed; changing it breaks the client's verification, " +
		"so a refused package is refused at download",
	registries.Docker: "a tag list names tags, not the digests refusals are recorded against; a refused image is refused at pull",
}

func TestListingFilterCoverage_EveryEcosystemDecided(t *testing.T) {
	for _, e := range registries.Ecosystems {
		if _, ok := listingFilterCoverage[e]; !ok {
			t.Errorf("ecosystem %q has no entry in listingFilterCoverage: either its listings hide refused versions (an empty reason, with a test) or the reason they cannot is written down", e)
		}
	}
	for e := range listingFilterCoverage {
		if !registries.ValidEcosystem(e) {
			t.Errorf("listingFilterCoverage names %q, which is not an ecosystem", e)
		}
	}
}
