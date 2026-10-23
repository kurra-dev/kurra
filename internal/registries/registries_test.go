package registries

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// The order of Ecosystems is a contract: delivery capability rows and the
// control coverage table follow it.
func TestEcosystemsOrder(t *testing.T) {
	want := []ecosystem.Ecosystem{
		"npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer",
		"terraform", "apt", "rpm", "apk", "docker", "helm",
	}
	if !slices.Equal(Ecosystems, want) {
		t.Errorf("Ecosystems = %v, want %v", Ecosystems, want)
	}
	if got := []ecosystem.Ecosystem{NPM, PyPI, Maven, NuGet, Go, Cargo, RubyGems, Composer, Terraform, Apt, RPM, Apk, Docker, Helm}; !slices.Equal(got, want) {
		t.Errorf("the ecosystem constants are %v, want %v", got, want)
	}
	if !slices.Equal(Ecosystems, ecosystem.All) {
		t.Errorf("Ecosystems = %v, but ecosystem.All = %v", Ecosystems, ecosystem.All)
	}
}

// addressingByName states the addressing rules by ecosystem name;
// AddressingFor derives them from the descriptors and must agree.
func addressingByName(eco ecosystem.Ecosystem, settings map[string]any) (Addressing, bool) {
	switch eco {
	case "docker", "terraform":
		return AddressingHostname, true
	case "helm":
		if oci, _ := settings["oci"].(bool); oci {
			return AddressingHostname, true
		}
		return AddressingPath, true
	case "npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer", "apt", "rpm", "apk":
		return AddressingPath, true
	}
	return "", false
}

func TestAddressingForAgreesWithTheNamedRules(t *testing.T) {
	names := append(ecosystem.Names(), "", "oci", "NPM", "Helm", "pypi-published", "terraform-modules")
	settings := []map[string]any{
		nil, {}, {"oci": true}, {"oci": false}, {"oci": "true"}, {"other": true},
	}
	for _, eco := range names {
		if got, want := ValidEcosystem(eco), slices.Contains(Ecosystems, ecosystem.Ecosystem(eco)); got != want {
			t.Errorf("ValidEcosystem(%q) = %v, want %v", eco, got, want)
		}
		for _, s := range settings {
			got, gotOK := AddressingFor(ecosystem.Ecosystem(eco), s)
			want, wantOK := addressingByName(ecosystem.Ecosystem(eco), s)
			if got != want || gotOK != wantOK {
				t.Errorf("AddressingFor(%q, %v) = %q, %v; want %q, %v", eco, s, got, gotOK, want, wantOK)
			}
		}
	}
}

func TestAddressingFor(t *testing.T) {
	tests := []struct {
		ecosystem ecosystem.Ecosystem
		settings  map[string]any
		want      Addressing
		ok        bool
	}{
		{NPM, nil, AddressingPath, true},
		{Maven, nil, AddressingPath, true},
		{Apt, nil, AddressingPath, true},
		{Apk, nil, AddressingPath, true},
		{Docker, nil, AddressingHostname, true},
		{Terraform, nil, AddressingHostname, true},
		{Helm, nil, AddressingPath, true},
		{Helm, map[string]any{SettingHelmOCI: false}, AddressingPath, true},
		{Helm, map[string]any{SettingHelmOCI: true}, AddressingHostname, true},
		{Helm, map[string]any{SettingHelmOCI: "true"}, AddressingPath, true},
		{"oci", nil, "", false},
		{"", nil, "", false},
	}
	for _, tt := range tests {
		got, ok := AddressingFor(tt.ecosystem, tt.settings)
		if got != tt.want || ok != tt.ok {
			t.Errorf("AddressingFor(%q, %v) = %q, %v; want %q, %v", tt.ecosystem, tt.settings, got, ok, tt.want, tt.ok)
		}
	}
}

func TestEveryEcosystemHasAddressing(t *testing.T) {
	for _, e := range Ecosystems {
		if _, ok := AddressingFor(e, nil); !ok {
			t.Errorf("ecosystem %q has no addressing rule", e)
		}
	}
}
