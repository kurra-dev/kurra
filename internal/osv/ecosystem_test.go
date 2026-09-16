package osv

import "testing"

func TestNormalizeEcosystem(t *testing.T) {
	tests := []struct {
		raw         string
		wantBase    string
		wantRelease string
		wantKurra   string
	}{
		{"npm", "npm", "", "npm"},
		{"PyPI", "PyPI", "", "pypi"},
		{"Go", "Go", "", "go"},
		{"crates.io", "crates.io", "", "cargo"},
		{"Maven", "Maven", "", "maven"},
		{"NuGet", "NuGet", "", "nuget"},
		{"Alpine:v3.17", "Alpine", "v3.17", ""},
		{"Debian:11", "Debian", "11", ""},
		{"Hex", "Hex", "", ""}, // no kurra adapter, no colon suffix either
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			base, release, kurra := NormalizeEcosystem(tt.raw)
			if base != tt.wantBase || release != tt.wantRelease || kurra != tt.wantKurra {
				t.Errorf("NormalizeEcosystem(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tt.raw, base, release, kurra, tt.wantBase, tt.wantRelease, tt.wantKurra)
			}
		})
	}
}
