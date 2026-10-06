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

func TestResolveSyncEcosystem(t *testing.T) {
	for name, want := range map[string]string{
		"npm": "npm", "PyPI": "PyPI", "pypi": "PyPI", "Go": "Go", "go": "Go",
		"crates.io": "crates.io", "cargo": "crates.io", "MAVEN": "Maven", "nuget": "NuGet",
	} {
		got, ok := ResolveSyncEcosystem(name)
		if !ok || got != want {
			t.Errorf("ResolveSyncEcosystem(%q) = (%q, %v), want (%q, true)", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "Alpine", "Alpine:v3.17", "docker", "rubygems"} {
		if got, ok := ResolveSyncEcosystem(name); ok {
			t.Errorf("ResolveSyncEcosystem(%q) = %q, want unsupported", name, got)
		}
	}
}

func TestSyncEcosystemsResolveToThemselves(t *testing.T) {
	got := SyncEcosystems()
	if len(got) != len(osvToKurra) {
		t.Fatalf("SyncEcosystems() = %v, want one per adapter mapping", got)
	}
	for _, eco := range got {
		if resolved, ok := ResolveSyncEcosystem(eco); !ok || resolved != eco {
			t.Errorf("ResolveSyncEcosystem(%q) = (%q, %v)", eco, resolved, ok)
		}
	}
}
