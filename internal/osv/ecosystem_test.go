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
		{"Ubuntu:22.04:LTS", "Ubuntu", "22.04:LTS", "apt"},
		{"Ubuntu:Pro:18.04:LTS", "Ubuntu", "Pro:18.04:LTS", "apt"},
		{"Ubuntu:25.10", "Ubuntu", "25.10", "apt"},
		{"SUSE:Linux Enterprise Server 15 SP5-LTSS", "SUSE", "Linux Enterprise Server 15 SP5-LTSS", "rpm"},
		{"SUSE:SLFO:1.2", "SUSE", "SLFO:1.2", "rpm"},
		{"openSUSE:Leap 15.6", "openSUSE", "Leap 15.6", "rpm"},
		{"openSUSE:Tumbleweed", "openSUSE", "Tumbleweed", "rpm"},
		{"Red Hat:enterprise_linux:9::appstream", "Red Hat", "enterprise_linux:9::appstream", ""}, // unmapped, see osvToKurra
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

func TestOSVFamilies(t *testing.T) {
	for kurra, want := range map[string][]string{
		"apt": {"Debian", "Ubuntu"},
		"rpm": {"AlmaLinux", "Rocky Linux", "SUSE", "openSUSE"},
		"apk": {"Alpine"},
		"npm": {"npm"},
	} {
		got := OSVFamilies(kurra)
		if len(got) != len(want) {
			t.Errorf("OSVFamilies(%q) = %v, want %v", kurra, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("OSVFamilies(%q) = %v, want %v", kurra, got, want)
			}
		}
	}
	if got := OSVFamilies("docker"); len(got) != 0 {
		t.Errorf("OSVFamilies(docker) = %v, want none", got)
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
