package terraformhosted

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
)

// A hosted package is filed in the catalog under the name a mirror files it
// under, in the hosted form of the terraform ecosystem.
func TestCatalogNamesMatchTheMirror(t *testing.T) {
	reg := registries.Registry{ID: "r1"}

	mod := moduleArtifact(reg, "acme", "vpc", "aws", "1.0.0", "ab")
	if mod.Name != tfregistry.ModuleName("acme", "vpc", "aws") || mod.Name != "modules/acme/vpc/aws" {
		t.Errorf("module name = %q", mod.Name)
	}
	prov := providerArtifact(reg, "acme", "lib", "1.0.0", "x.zip", "linux_amd64", "cd")
	if prov.Name != tfregistry.ProviderName("acme", "lib") || prov.Name != "providers/acme/lib" {
		t.Errorf("provider name = %q", prov.Name)
	}

	for _, a := range []string{mod.Ecosystem, prov.Ecosystem} {
		if eco, hosted := catalog.SplitEcosystem(a); eco != "terraform" || !hosted {
			t.Errorf("SplitEcosystem(%q) = %q, %v; want terraform, true", a, eco, hosted)
		}
	}
}
