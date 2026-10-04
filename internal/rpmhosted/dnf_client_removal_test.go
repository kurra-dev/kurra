package rpmhosted_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const dnfInstall = `dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test && rpm -q kurra-test`

// Real dnf from a clean cache: an installation of a removed package fails and
// other packages still install, a restore makes it installable again, and after
// a purge it fails for good. The upload of the removed package is refused
// throughout.
func TestDNF_RemovedPackageCannotBeInstalledUntilRestored(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	const opts = "gpgcheck=0\nrepo_gpgcheck=0\n"

	if out, err := c.run("corp", opts, dnfInstall); err != nil {
		t.Fatalf("install before the removal failed: %v\n%s", err, out)
	}

	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	out, err := c.run("corp", opts, dnfInstall)
	if err == nil {
		t.Fatalf("dnf installed a removed package:\n%s", out)
	}
	if !strings.Contains(out, "No match") && !strings.Contains(out, "Unable to find a match") {
		t.Errorf("dnf did not report that the package is unknown:\n%s", out)
	}
	if out, err := c.run("corp", opts, `dnf --disablerepo='*' --enablerepo=kurra install -y vfy-sup && rpm -q vfy-sup`); err != nil {
		t.Fatalf("an untouched package no longer installs: %v\n%s", err, out)
	}
	if rec := e.upload(t, e.hosted, testRPM(t)); rec.Code != http.StatusConflict {
		t.Fatalf("upload of the removed package = %d, want 409", rec.Code)
	}

	e.mustAdmin(t, e.hosted, http.StatusOK, "restore", tokenAdmin, kurraTest)
	if out, err := c.run("corp", opts, dnfInstall); err != nil {
		t.Fatalf("install after the restore failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}

	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
	if out, err := c.run("corp", opts, dnfInstall); err == nil {
		t.Fatalf("dnf installed a purged package:\n%s", out)
	}
	e.mustAdmin(t, e.hosted, http.StatusConflict, "restore", tokenAdmin, kurraTest)
}

// With tenant signing, dnf still sees the removed package in the signed
// repodata until the tenant signs the new snapshot, and the install fails
// because the file is gone. Once the new snapshot is signed the package is
// unknown; after a restore and another signature it installs again.
func TestDNF_RemovalUnderTenantSigningWaitsForANewSignature(t *testing.T) {
	e := newEnv(t)
	c := newDNFClient(t, e)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t))
	sign := func() {
		t.Helper()
		revision, repomd := e.pending(t, e.signed)
		requireStatus(t, e.putSignature(e.signed, fmt.Sprintf("revision=%d", revision), s.sign(t, repomd)), http.StatusOK)
	}
	sign()
	opts := fmt.Sprintf("gpgcheck=0\nrepo_gpgcheck=1\ngpgkey=http://x:%s@%s/rpm/signed/repodata/repomd.xml.key\n", tokenMember, c.host)
	install := func() (string, error) { return c.run("signed", opts, dnfInstall) }

	if out, err := install(); err != nil {
		t.Fatalf("install before the removal failed: %v\n%s", err, out)
	}

	e.mustAdmin(t, e.signed, http.StatusOK, "remove", tokenAdmin, kurraTest)
	out, err := install()
	if err == nil {
		t.Fatalf("dnf installed a removed package from the old signed repodata:\n%s", out)
	}
	if reqs := c.requested(); !strings.Contains(reqs, "404 GET /rpm/signed/Packages/"+kurraTestFile) {
		t.Errorf("dnf did not try the removed file, so it did not see the old listing:\n%s", reqs)
	}

	sign()
	out, err = install()
	if err == nil {
		t.Fatalf("dnf installed a removed package after the new snapshot was signed:\n%s", out)
	}
	if !strings.Contains(out, "No match") && !strings.Contains(out, "Unable to find a match") {
		t.Errorf("dnf did not report that the package is unknown:\n%s", out)
	}

	e.mustAdmin(t, e.signed, http.StatusOK, "restore", tokenAdmin, kurraTest)
	sign()
	if out, err := install(); err != nil {
		t.Fatalf("install after the restore and a new signature failed: %v\n%s", err, out)
	}
}
