package registries

import "testing"

func TestAddressingFor(t *testing.T) {
	tests := []struct {
		ecosystem string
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
