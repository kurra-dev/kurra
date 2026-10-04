package apthosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// Real apt: a client that holds the index of a removed package gets a 404 for
// the file, one that updates no longer sees the package and other packages
// still install, a restore makes the package installable after the next
// update, and after a purge it stays gone.
func TestAPT_RemovedPackageIsGoneUntilRestored(t *testing.T) {
	for _, image := range []string{"debian:bookworm-slim", "debian:trixie-slim"} {
		t.Run(image, func(t *testing.T) {
			e := newEnv(t)
			c := newAptClient(t, e, image)
			hello := deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"}
			e.publish(t, e.hosted, "stable", hello)
			e.publish(t, e.hosted, "stable", deb{name: "kurra-other", version: "1.0-1", arch: "amd64"})
			c.configure("corp", "", true)

			if out, err := c.exec("set -e\napt-get update\napt-get install -y kurra-hello\n"); err != nil {
				t.Fatalf("install before the removal: %s", aptFailure(c, err, out))
			}

			ref := ref("kurra-hello", "1.0-1", "amd64")
			e.remove(t, e.hosted, ref)
			// The client's index still names the file, and the file is a 404.
			out, err := c.exec("apt-get install -y --reinstall kurra-hello 2>&1")
			if err == nil {
				t.Fatalf("apt reinstalled a removed package from its old index:\n%s", out)
			}
			if !strings.Contains(c.requested(), "404 GET /apt/corp/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb") {
				t.Errorf("apt did not ask for the removed file:\n%s", c.requested())
			}

			// After an update the package is not offered, and others install.
			out, err = c.exec(`set -e
apt-get update
cd /tmp && apt-get download kurra-other
apt-cache policy kurra-hello
`)
			if err != nil {
				t.Fatalf("update after the removal: %s", aptFailure(c, err, out))
			}
			if _, policy, _ := strings.Cut(out, "kurra-hello:"); strings.Contains(policy, "/apt/corp") {
				t.Errorf("apt still offers the removed package from the repository:\n%s", out)
			}
			// apt says it cannot download the package, and does not try.
			out, _ = c.exec("apt-get install -y --reinstall kurra-hello 2>&1")
			if !strings.Contains(out, "cannot be downloaded") {
				t.Fatalf("apt did not say that the removed package cannot be downloaded:\n%s", out)
			}

			requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref), http.StatusOK)
			if out, err := c.exec("set -e\napt-get update\napt-get install -y --reinstall kurra-hello\n"); err != nil {
				t.Fatalf("install after the restore: %s", aptFailure(c, err, out))
			}

			e.remove(t, e.hosted, ref)
			requireStatus(t, e.adminPost(e.hosted, "purge", tokenAdmin, ref), http.StatusOK)
			out, _ = c.exec("apt-get update 2>&1 && apt-get install -y --reinstall kurra-hello 2>&1")
			if !strings.Contains(out, "cannot be downloaded") {
				t.Fatalf("apt did not say that the purged package cannot be downloaded:\n%s", out)
			}
			requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref), http.StatusConflict)
		})
	}
}

// With tenant signing the signed Release keeps listing a removed package until
// the tenant signs the new snapshot; apt then fails on the missing file, and
// after the new signature does not see the package at all.
func TestAPT_RemovalUnderTenantSigningWaitsForANewSignature(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	e.publish(t, e.signed, "stable", deb{name: "kurra-other", version: "1.0-1", arch: "amd64"})
	e.signAndActivate(t, e.signed, "stable", s)
	c.configure("signed", string(s.public(t)), false)
	if out, err := c.exec("set -e\napt-get update\n"); err != nil {
		t.Fatalf("update: %s", aptFailure(c, err, out))
	}

	e.remove(t, e.signed, ref("kurra-hello", "1.0-1", "amd64"))
	out, err := c.exec("apt-get update 2>&1 && apt-get install -y kurra-hello 2>&1")
	if err == nil {
		t.Fatalf("apt installed a removed package from the old signed Release:\n%s", out)
	}
	if !strings.Contains(c.requested(), "404 GET /apt/signed/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb") {
		t.Errorf("apt did not try the removed file, so it did not see the old listing:\n%s", c.requested())
	}

	e.signAndActivate(t, e.signed, "stable", s)
	out, err = c.exec("apt-get update 2>&1 && apt-get install -y kurra-hello 2>&1")
	if err == nil {
		t.Fatalf("apt installed a removed package after the new snapshot was signed:\n%s", out)
	}
	if !strings.Contains(out, "Unable to locate package") && !strings.Contains(out, "has no installation candidate") {
		t.Errorf("apt did not report that the package is unknown:\n%s", out)
	}
	if out, err := c.exec("cd /tmp && apt-get download kurra-other 2>&1"); err != nil {
		t.Fatalf("an untouched package no longer installs: %v\n%s", err, out)
	}

	requireStatus(t, e.adminPost(e.signed, "restore", tokenAdmin, ref("kurra-hello", "1.0-1", "amd64")), http.StatusOK)
	e.signAndActivate(t, e.signed, "stable", s)
	if out, err := c.exec("set -e\napt-get update\napt-get install -y kurra-hello\n"); err != nil {
		t.Fatalf("install after the restore and a new signature: %s", aptFailure(c, err, out))
	}
}
