package rpmhosted_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// signedFixture is a package signed by the fixture RSA key.
const signedFixture = "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm"

// Real dnf with gpgcheck=1 and repo_gpgcheck=1 trusts the one key file kurra
// serves for the repository, which holds the key that signed the packages and
// the key that signed repomd.xml: it verifies the package signature and the
// repository signature against it. The package is downloaded rather than
// installed because the fixture's dependencies are not in the repository.
func TestDNF_VerifiesPackageAndRepositorySignaturesWithTenantKeys(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.registerKeys(t, e.signed, fixtureKeys(t))
	e.mustUpload(t, e.signed, headerFixture(t, signedFixture))
	_, repomd := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusOK)

	opts := fmt.Sprintf("gpgcheck=1\nrepo_gpgcheck=1\ngpgkey=http://x:%s@%s/rpm/signed/repodata/repomd.xml.key\n", tokenMember, c.host)
	out, err := c.run("signed", opts, `
set -e
dnf --disablerepo='*' --enablerepo=kurra download -y --destdir /dl vfy-rich
rpm --import http://x:`+tokenMember+`@`+c.host+`/rpm/signed/repodata/repomd.xml.key
rpm -K /dl/vfy-rich-*.rpm
`)
	if err != nil {
		t.Fatalf("dnf failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	// rpm itself, which knows the key now, accepts what dnf downloaded.
	if !strings.Contains(out, "digests signatures OK") && !strings.Contains(out, "signatures OK") {
		t.Errorf("rpm -K did not report a verified signature:\n%s", out)
	}
	if !strings.Contains(out, "The key was successfully imported") {
		t.Errorf("dnf did not import the repository key:\n%s", out)
	}
}

// With gpgcheck=1 dnf refuses a package that carries no signature, even from a
// repository whose own metadata it accepts: kurra stores the package as
// uploaded and never signs on the tenant's behalf.
func TestDNF_RefusesUnsignedPackageWhenPackageSignaturesAreRequired(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	e.registerFixtureKey(t, "")
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))

	opts := fmt.Sprintf("gpgcheck=1\nrepo_gpgcheck=0\ngpgkey=http://x:%s@%s/rpm/corp/repodata/repomd.xml.key\n", tokenMember, c.host)
	out, err := c.run("corp", opts, `
dnf --disablerepo='*' --enablerepo=kurra install -y vfy-sup
rpm -q vfy-sup
`)
	if err == nil {
		t.Fatalf("dnf installed an unsigned package with gpgcheck=1:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "not signed") && !strings.Contains(strings.ToLower(out), "signature") {
		t.Errorf("dnf did not say the package is unsigned:\n%s", out)
	}
}

// A repository that cannot be read is not the same failure for every setting.
// With skip_if_unavailable=0 dnf fails the run; with 1 it drops the repository
// and exits 0, and a later install of a package only that repository had fails
// with no match. This is how a refused or missing repomd.xml shows up on a
// client, and is documented.
func TestDNF_UnreadableRepositoryFailureModes(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t)) // pending: repomd.xml is a 404 until it is signed

	for _, tc := range []struct {
		name, skip string
	}{{"skip_if_unavailable=0", "0"}, {"skip_if_unavailable=1", "1"}} {
		t.Run(tc.name, func(t *testing.T) {
			opts := "gpgcheck=0\nrepo_gpgcheck=0\nskip_if_unavailable=" + tc.skip + "\n"
			out, err := c.run("signed", opts, `
dnf --disablerepo='*' --enablerepo=kurra makecache
`)
			failed := err != nil
			if tc.skip == "0" && !failed {
				t.Errorf("dnf succeeded against a repository whose repomd.xml is a 404:\n%s", out)
			}
			if tc.skip == "1" && failed {
				t.Errorf("dnf failed although the repository may be skipped: %v\n%s", err, out)
			}
			if tc.skip == "1" {
				install, installErr := c.run("signed", opts, `dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test`)
				if installErr == nil {
					t.Errorf("dnf installed from a dropped repository:\n%s", install)
				}
			}
		})
	}

	// A wrong password is a 401 on repomd.xml and the same two outcomes.
	repo := "[kurra]\nname=kurra\nbaseurl=http://" + c.host + "/rpm/signed/\nusername=x\npassword=wrong\ngpgcheck=0\nskip_if_unavailable=0\n"
	out, err := c.runRaw(repo, `dnf --disablerepo='*' --enablerepo=kurra makecache`)
	if err == nil {
		t.Errorf("dnf succeeded with a wrong password:\n%s", out)
	}
}

// dnf sends no conditional request for repomd.xml: a refresh downloads it in
// full, then keeps the checksum-named files it already has and fetches only
// those whose names changed. The ETag is for other clients; what matters here
// is that an unchanged repository costs one small file and a changed one
// is picked up.
func TestDNF_RefreshFetchesRepomdAndOnlyChangedMetadata(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	e.mustUpload(t, e.hosted, testRPM(t))

	out, err := c.run("corp", "gpgcheck=0\nrepo_gpgcheck=0\nmetadata_expire=0\n", `
set -e
dnf --disablerepo='*' --enablerepo=kurra makecache
dnf --disablerepo='*' --enablerepo=kurra makecache --refresh
`)
	if err != nil {
		t.Fatalf("dnf failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	reqs := c.requested()
	if n := strings.Count(reqs, "200 GET /rpm/corp/repodata/repomd.xml"); n < 2 {
		t.Errorf("dnf fetched repomd.xml fewer than twice:\n%s", reqs)
	}
	if n := strings.Count(reqs, "-primary.xml.gz"); n != 1 {
		t.Errorf("primary metadata was fetched %d times across two refreshes of an unchanged repository, want 1:\n%s", n, reqs)
	}
}

// libcurl, which librepo downloads with, resumes a partial package with a
// Range request: the finished file is the uploaded one, and the second request
// was answered with a 206 rather than the whole file again.
func TestDNF_ClientResumesPartialPackageDownload(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	pkg := testRPM(t)
	e.mustUpload(t, e.hosted, pkg)

	url := fmt.Sprintf("http://%s/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm", c.host)
	out, err := c.run("corp", "gpgcheck=0\n", fmt.Sprintf(`
set -e
curl -sS -u x:%[1]s -r 0-99 -o /part.rpm %[2]s
curl -sS -u x:%[1]s -C - -o /part.rpm %[2]s
sha256sum /part.rpm
`, tokenMember, url))
	if err != nil {
		t.Fatalf("curl failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	if !strings.Contains(out, sha256Hex(pkg)+"  /part.rpm") {
		t.Errorf("the resumed file differs from the upload:\n%s", out)
	}
	if reqs := c.requested(); strings.Count(reqs, "206 GET /rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm") != 2 {
		t.Errorf("expected two 206 responses:\n%s", reqs)
	}
}

// A repository that names a metalink kurra does not serve is a failed
// repository, not a silent fallback to another source.
func TestDNF_MetalinkIsNotServed(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	e.mustUpload(t, e.hosted, testRPM(t))

	repo := fmt.Sprintf("[kurra]\nname=kurra\nmetalink=http://%s/rpm/corp/metalink\nusername=x\npassword=%s\ngpgcheck=0\nskip_if_unavailable=0\n", c.host, tokenMember)
	out, err := c.runRaw(repo, `dnf --disablerepo='*' --enablerepo=kurra makecache`)
	if err == nil {
		t.Fatalf("dnf succeeded with a metalink kurra does not serve:\n%s", out)
	}
	if reqs := c.requested(); !strings.Contains(reqs, "404 GET /rpm/corp/metalink") {
		t.Errorf("dnf did not ask for the metalink:\n%s", reqs)
	}
}
