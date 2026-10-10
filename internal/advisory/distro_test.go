package advisory

import "testing"

func TestSourceName(t *testing.T) {
	for _, tc := range []struct {
		eco, name, source, path, want string
	}{
		{"apt", "libperl5.36", "perl", "pool/main/p/perl/libperl5.36_1_amd64.deb", "perl"},
		{"apt", "libperl5.36", "", "pool/main/p/perl/libperl5.36_1_amd64.deb", "perl"},
		{"apt", "libssl3", "", "pool/main/o/openssl/libssl3_1_amd64.deb", "openssl"},
		{"apt", "odd", "", "somewhere/odd_1_amd64.deb", "odd"},
		{"apt", "odd", "", "pool/odd_1_amd64.deb", "odd"},
		{"cargo", "serde", "", "pool/main/p/perl/x", "serde"},
	} {
		if got := SourceName(tc.eco, tc.name, tc.source, tc.path); got != tc.want {
			t.Errorf("SourceName(%q, %q, %q, %q) = %q, want %q", tc.eco, tc.name, tc.source, tc.path, got, tc.want)
		}
	}
	if !IsDistro("apt") || IsDistro("npm") {
		t.Error("IsDistro: apt is a distro, npm is not")
	}
}
