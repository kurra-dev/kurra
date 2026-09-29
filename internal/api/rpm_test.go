package api

import "testing"

func TestRpmParsePackageFilename(t *testing.T) {
	cases := []struct {
		path       string
		name, vers string
		ok         bool
	}{
		{"Packages/b/bash-5.2.15-1.fc38.x86_64.rpm", "bash", "5.2.15-1.fc38", true},
		{"bash-5.2.15-1.fc38.x86_64.rpm", "bash", "5.2.15-1.fc38", true},
		// Name itself contains a hyphen — release/version stay hyphen-free
		// per RPM packaging policy, so the split still lands correctly.
		{"python3-pip-23.2.1-1.fc38.noarch.rpm", "python3-pip", "23.2.1-1.fc38", true},
		{"glibc-common-2.37-4.fc38.x86_64.rpm", "glibc-common", "2.37-4.fc38", true},
		{"not-an-rpm.txt", "", "", false},
		{"toofew.rpm", "", "", false},
		{"onlyname-1.0.rpm", "", "", false},
	}
	for _, tc := range cases {
		name, vers, ok := rpmParsePackageFilename(tc.path)
		if ok != tc.ok || name != tc.name || vers != tc.vers {
			t.Errorf("rpmParsePackageFilename(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.path, name, vers, ok, tc.name, tc.vers, tc.ok)
		}
	}
}

func TestRpmIsRepomd(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"repodata/repomd.xml", true},
		{"repodata/repomd.xml.asc", true},
		{"repodata/deadbeef-primary.xml.gz", false},
		{"Packages/b/bash-5.2.15-1.fc38.x86_64.rpm", false},
	}
	for _, tc := range cases {
		if got := rpmIsRepomd(tc.path); got != tc.want {
			t.Errorf("rpmIsRepomd(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
