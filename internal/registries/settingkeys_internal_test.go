package registries

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// An ecosystem added to Ecosystems fails here until it has a row in
// settingKeys, even if that row is empty.
func TestSettingKeys_EveryEcosystemHasARow(t *testing.T) {
	for _, eco := range ecosystem.All {
		if _, ok := settingKeys[eco]; !ok {
			t.Errorf("ecosystem %q has no row in settingKeys", eco)
		}
	}
	for eco, keys := range settingKeys {
		if !ValidEcosystem(string(eco)) {
			t.Errorf("settingKeys has a row for %q, which is not an ecosystem", eco)
		}
		for key, scope := range keys {
			if scope == 0 || scope&^scopeBoth != 0 {
				t.Errorf("%s.%s: scope %b is not mirror, hosted or both", eco, key, scope)
			}
			if key == SettingDeliveryMode {
				t.Errorf("%s lists %s, which every ecosystem takes and ValidateSettings checks first", eco, key)
			}
		}
	}
}

func TestSettingKeys_AreSortedAndDistinct(t *testing.T) {
	for _, eco := range Ecosystems {
		for _, kind := range []Kind{KindMirror, KindHosted} {
			keys := SettingKeys(eco, kind)
			if !slices.IsSorted(keys) || len(slices.Compact(slices.Clone(keys))) != len(keys) {
				t.Errorf("%s %s: SettingKeys = %v, want sorted and distinct", eco, kind, keys)
			}
		}
	}
}

func TestWithArticle(t *testing.T) {
	for eco, want := range map[ecosystem.Ecosystem]string{
		ecosystem.NPM: "an npm", ecosystem.RPM: "an rpm", ecosystem.Apt: "an apt", ecosystem.Apk: "an apk", ecosystem.Cargo: "a cargo", ecosystem.Go: "a go", ecosystem.PyPI: "a pypi",
		ecosystem.NuGet: "a nuget", ecosystem.Maven: "a maven", ecosystem.Docker: "a docker", ecosystem.Helm: "a helm", ecosystem.Terraform: "a terraform", "": "a ",
	} {
		if got := withArticle(eco); got != want {
			t.Errorf("withArticle(%q) = %q, want %q", eco, got, want)
		}
	}
}
