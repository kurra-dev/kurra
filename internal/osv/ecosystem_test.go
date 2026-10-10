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
		{"RubyGems", "RubyGems", "", "rubygems"},
		{"Packagist", "Packagist", "", "composer"},
		{"Alpine:v3.17", "Alpine", "v3.17", "apk"},
		{"Debian", "Debian", "", "apt"},
		{"Debian:11", "Debian", "11", "apt"},
		{"Rocky Linux:9", "Rocky Linux", "9", "rpm"},
		{"AlmaLinux:8", "AlmaLinux", "8", "rpm"},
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

// Every supported ecosystem maps to a kurra adapter.
func TestSyncEcosystems(t *testing.T) {
	got := SyncEcosystems()
	if len(got) != len(osvToKurra) {
		t.Fatalf("SyncEcosystems() = %v, want one per adapter mapping", got)
	}
	for _, eco := range got {
		if _, _, kurra := NormalizeEcosystem(eco); kurra == "" {
			t.Errorf("%q has no kurra adapter", eco)
		}
	}
}
