package advisory

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/osv"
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

func TestVerdictVersionAndEpochs(t *testing.T) {
	for _, tc := range []struct{ eco, in, want string }{
		{"apt", "1:2.3-4", "2.3-4"},
		{"apt", "2.3-4", "2.3-4"},
		{"rpm", "2:1.0-1.el9", "1.0-1.el9"},
		{"apk", "1.2.3-r0", "1.2.3-r0"},
		{"cargo", "1:2", "1:2"},
	} {
		if got := VerdictVersion(tc.eco, tc.in); got != tc.want {
			t.Errorf("VerdictVersion(%q, %q) = %q, want %q", tc.eco, tc.in, got, tc.want)
		}
	}
	if !HasEpoch("1:2.0") || HasEpoch("2.0") || HasEpoch("x:2.0") || HasEpoch(":2.0") {
		t.Error("HasEpoch: only a numeric prefix before a colon is an epoch")
	}
}

func TestAffectsDistro_EpochIsOnlyTrustedWhenTheVersionHasOne(t *testing.T) {
	// Debian fixed this in 1:2.3-4 (the package carries an epoch of 1).
	aff := osv.Affected{
		Package: osv.Package{Ecosystem: "Debian:12", Name: "x"},
		Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "1:2.3-4"}}}},
	}
	// A pull sees "2.3-4" only; read against the epoch it would look older
	// than the fix and a fixed package would be refused.
	if got, ok := AffectsDistro("apt", "Debian:12", "2.3-4", aff); got || !ok {
		t.Errorf("fixed version without a known epoch: got (%v, %v), want not affected", got, ok)
	}
	if got, ok := AffectsDistro("apt", "Debian:12", "2.3-3", aff); !got || !ok {
		t.Errorf("older version without a known epoch: got (%v, %v), want affected", got, ok)
	}
	// Read from the package itself, the epoch is exact.
	if got, ok := AffectsDistro("apt", "Debian:12", "1:2.3-4", aff); got || !ok {
		t.Errorf("fixed version with its epoch: got (%v, %v), want not affected", got, ok)
	}
	if got, ok := AffectsDistro("apt", "Debian:12", "2:2.0-1", aff); got || !ok {
		t.Errorf("a later epoch is newer than the fix: got (%v, %v), want not affected", got, ok)
	}
	if got, ok := AffectsDistro("apt", "Debian:13", "2.3-3", aff); got || !ok {
		t.Errorf("another release's entry: got (%v, %v), want not affected", got, ok)
	}
	// The advisory itself is not modified.
	if aff.Ranges[0].Events[1].Fixed != "1:2.3-4" {
		t.Error("AffectsDistro modified the advisory")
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

// SUSE-SU-2024:0030-1 names no epoch, as no SUSE record does, so a package
// carrying one is judged on its version and release alone.
func TestAffectsDistro_AnAdvisoryWithoutAnEpochIgnoresThePackagesEpoch(t *testing.T) {
	const release = "openSUSE:Leap 15.5"
	aff := osv.Affected{
		Package: osv.Package{Ecosystem: release, Name: "libcryptopp"},
		Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "8.6.0-150400.3.3.1"}}}},
	}
	if got, ok := AffectsDistro("rpm", release, "1:8.6.0-150400.3.2.1", aff); !got || !ok {
		t.Errorf("older package with an epoch: got (%v, %v), want affected", got, ok)
	}
	if got, ok := AffectsDistro("rpm", release, "1:8.6.0-150400.3.3.1", aff); got || !ok {
		t.Errorf("fixed package with an epoch: got (%v, %v), want not affected", got, ok)
	}

	// A Rocky advisory states its epoch, so the package's is compared.
	rocky := osv.Affected{
		Package: osv.Package{Ecosystem: "Rocky Linux:9", Name: "openssl"},
		Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "1:3.0.7-16.el9_2"}}}},
	}
	if got, ok := AffectsDistro("rpm", "Rocky Linux:9", "0:3.0.7-99.el9_2", rocky); !got || !ok {
		t.Errorf("an epoch below the advisory's: got (%v, %v), want affected", got, ok)
	}
}
