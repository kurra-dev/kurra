package advisory

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
)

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
	if !IsDistro("apt") || !IsDistro("apk") || IsDistro("npm") {
		t.Error("IsDistro: apt and apk are distros, npm is not")
	}
}

func TestRelease(t *testing.T) {
	for _, tc := range []struct{ eco, mirror, path, want string }{
		{"apt", "Debian:12", "pool/main/p/perl/perl_1_amd64.deb", "Debian:12"},
		{"apt", "", "pool/main/p/perl/perl_1_amd64.deb", ""},
		{"apk", "", "v3.20/main/x86_64/curl-8-r0.apk", "Alpine:v3.20"},
		{"apk", "Debian:12", "v3.19/community/x86_64/jq-1-r0.apk", "Alpine:v3.19"},
		{"apk", "", "edge/main/x86_64/curl-8-r0.apk", ""},
		{"apk", "", "latest-stable/main/x86_64/curl-8-r0.apk", ""},
		{"cargo", "x", "v3.20/x", ""},
		{"rpm", "Rocky Linux:9", "Packages/c/curl-7.76.1-26.el9.x86_64.rpm", "Rocky Linux:9"},
		{"rpm", "", "Packages/c/curl-7.76.1-26.el9.x86_64.rpm", ""},
	} {
		if got := Release(tc.eco, tc.mirror, tc.path); got != tc.want {
			t.Errorf("Release(%q, %q, %q) = %q, want %q", tc.eco, tc.mirror, tc.path, got, tc.want)
		}
	}
}

func TestReleases_AcrossMirrorsAndBranches(t *testing.T) {
	apt := catalog.DistroVersion{Releases: []string{"Debian:12", "Debian:13", "Debian:12"}, PathHeads: []string{"pool"}}
	if got := Releases("apt", apt); len(got) != 2 || got[0] != "Debian:12" || got[1] != "Debian:13" {
		t.Errorf("apt releases = %v", got)
	}
	apk := catalog.DistroVersion{PathHeads: []string{"v3.19", "v3.20", "edge"}}
	if got := Releases("apk", apk); len(got) != 2 || got[0] != "Alpine:v3.19" || got[1] != "Alpine:v3.20" {
		t.Errorf("apk releases = %v, want the two stable branches", got)
	}
}
