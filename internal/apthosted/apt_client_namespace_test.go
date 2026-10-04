package apthosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// Real apt through a mirror of the tenant's signed repository: once apt has
// refreshed its lists through the mirror, uploading a package of a name the
// mirror lists to a hosted registry is refused until an administrator records
// an override; after the upload the mirror refuses that package's file with a
// 403, apt aborts the install that asks for it, and an unrelated package still
// installs.
func TestAPT_PublicNameIsRefusedUntilOverriddenThenTheMirrorDeniesIt(t *testing.T) {
	e := newEnv(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", deb{name: "kurra-hello", version: "1.0-1", arch: "amd64"})
	e.publish(t, e.signed, "stable", deb{name: "kurra-other", version: "2.0-1", arch: "amd64"})
	e.signAndActivate(t, e.signed, "stable", s)
	chainMirror(t, e, "chain")
	e.enableNamespace(t)
	c.configure("chain", string(s.public(t)), false)

	if out, err := c.exec("apt-get update 2>&1"); err != nil {
		t.Fatalf("update through the mirror: %s", aptFailure(c, err, out))
	}

	rec := e.uploadNamed(t, e.hosted, "kurra-hello")
	requireStatus(t, rec, http.StatusConflict)
	t.Logf("the refusal of an upload of a name a mirror lists:\n%s", rec.Body.String())
	if !strings.Contains(rec.Body.String(), "shadow_public_override") {
		t.Errorf("the refusal does not name the override: %s", rec.Body.String())
	}

	body := map[string]string{"ecosystem": "apt", "name": "kurra-hello"}
	requireStatus(t, e.apiCall(http.MethodPut, "/shadow-overrides", tokenAdmin, body), http.StatusOK)
	e.mustUploadNamed(t, e.hosted, "kurra-hello")

	out, err := c.exec("apt-get install -y kurra-hello kurra-other 2>&1; echo exit=$?")
	if !strings.Contains(out, "exit=100") {
		t.Fatalf("apt did not abort the install (err %v):\n%s\nrequests:\n%s", err, out, c.requested())
	}
	if !strings.Contains(c.requested(), "403 GET /apt/chain/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb") {
		t.Errorf("the mirror did not refuse the file with a 403:\n%s", c.requested())
	}
	t.Logf("what apt prints when the mirror refuses a package after the name was hosted:\n%s", out)

	out, err = c.exec("apt-get install -y kurra-other 2>&1 && dpkg -s kurra-other | grep -E '^Status:'")
	if err != nil || !strings.Contains(out, "Status: install ok installed") {
		t.Fatalf("an unrelated package: %s", aptFailure(c, err, out))
	}
}

// A repository that strict mode keeps a name out of: an upload is an
// admin-API call, so apt is not involved in the refusal; what it sees is a
// repository that lists the reserved name and not the refused one.
func TestAPT_StrictModeKeepsAnUnreservedNameOutOfTheRepository(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	c := newAptClient(t, e, "debian:bookworm-slim")
	reg := e.newHosted(t, e.tenant, true)
	e.mustReserve(t, reg, "kurra-*")
	e.mustUploadNamed(t, reg, "kurra-hello")
	requireStatus(t, e.uploadNamed(t, reg, "stranger"), http.StatusForbidden)

	c.configure(reg.Slug, "", true)
	out, err := c.exec("apt-get update 2>&1 && apt-cache policy kurra-hello stranger 2>&1")
	if err != nil {
		t.Fatalf("update: %s", aptFailure(c, err, out))
	}
	if !strings.Contains(out, "/apt/"+reg.Slug) {
		t.Errorf("apt does not offer the reserved name:\n%s", out)
	}
	if strings.Contains(out, "stranger:") {
		t.Errorf("apt knows the refused name:\n%s", out)
	}
}
