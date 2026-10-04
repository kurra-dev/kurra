package rpmhosted_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var repodataHref = regexp.MustCompile(`href="(repodata/[^"]+)"`)

// staticRepoOf serves a copy of what the other tenant's hosted registry
// serves now, as a public repository a mirror can point at: its repodata and
// the named package files.
func staticRepoOf(t *testing.T, e *env, files ...string) *httptest.Server {
	t.Helper()
	read := func(path string) []byte {
		rec := e.get("/rpm/"+hostedSlug+"/"+path, tokenOther)
		requireStatus(t, rec, http.StatusOK)
		return rec.Body.Bytes()
	}
	content := map[string][]byte{}
	repomd := read("repodata/repomd.xml")
	content["/repodata/repomd.xml"] = repomd
	for _, m := range repodataHref.FindAllStringSubmatch(string(repomd), -1) {
		content["/"+m[1]] = read(m[1])
	}
	for _, f := range files {
		content["/Packages/"+f] = read("Packages/" + f)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := content[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Real dnf installs from a mirror until the tenant hosts a package of the same
// name; from then on the mirror's listing still names the package, but the
// download is refused with a 403 and dnf aborts the transaction instead of
// falling back to another repository. With the hosted repository ahead of the
// mirror by priority, dnf never asks the mirror for the file.
func TestDNF_MirrorRefusesAPackageTheTenantHosts(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "unrelated")
	c := newDNFClient(t, e)

	// A public repository that has vfy-sup, mirrored by the tenant.
	// The other tenant has its own mirror that lists the name, which is not
	// what is being tested here.
	e.handler.Guardrail = nil
	requireStatus(t, serve(e.router, uploadRequest(t, tokenOther, e.uploadPath(e.otherTenant, e.otherHosted.ID), rpmFixture(t, "vfy-sup"))), http.StatusCreated)
	e.handler.Guardrail = n.guardrail
	public := staticRepoOf(t, e, "vfy-sup-1.0-1.noarch.rpm")
	mirror := e.newMirror(t, e.tenant, public.URL)

	repoFile := func(sections ...[3]string) string {
		var b strings.Builder
		for _, s := range sections {
			fmt.Fprintf(&b, "[%s]\nname=%s\nbaseurl=http://%s/rpm/%s/\nusername=x\npassword=%s\ngpgcheck=0\npriority=%s\n", s[0], s[0], c.host, s[1], tokenMember, s[2])
		}
		return b.String()
	}
	mirrorOnly := repoFile([3]string{"mirror", mirror.Slug, "99"})

	out, err := c.runRaw(mirrorOnly, `
set -e
dnf --disablerepo='*' --enablerepo=mirror install -y vfy-sup
rpm -q vfy-sup
`)
	if err != nil {
		t.Fatalf("dnf install from the mirror failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}

	// Hosting the name is refused while the mirror lists it, until an
	// administrator records an override.
	hosted := e.newHosted(t, e.tenant, false)
	requireStatus(t, e.uploadNamed(t, hosted, "vfy-sup"), http.StatusConflict)
	requireStatus(t, e.apiCall(http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "rpm", "name": "vfy-sup"}), http.StatusOK)
	e.mustUploadNamed(t, hosted, "vfy-sup")

	out, err = c.runRaw(mirrorOnly, `
dnf --disablerepo='*' --enablerepo=mirror install -y vfy-sup
`)
	t.Logf("dnf output for a denied package:\n%s", out)
	if err == nil {
		t.Fatalf("dnf installed a package the tenant hosts from the mirror:\n%s", out)
	}
	if !strings.Contains(out, "403") {
		t.Errorf("dnf output does not show the 403:\n%s", out)
	}
	if reqs := c.requested(); !strings.Contains(reqs, "403 GET /rpm/"+mirror.Slug+"/Packages/vfy-sup-1.0-1.noarch.rpm") {
		t.Errorf("requests:\n%s", reqs)
	}

	// With the hosted repository first by priority, dnf takes the package from
	// it and never asks the mirror for the file.
	before := len(strings.Split(c.requested(), "\n"))
	out, err = c.runRaw(repoFile([3]string{"hosted", hosted.Slug, "10"}, [3]string{"mirror", mirror.Slug, "99"}), `
set -e
dnf --disablerepo='*' --enablerepo=hosted --enablerepo=mirror install -y vfy-sup
rpm -q vfy-sup
`)
	if err != nil {
		t.Fatalf("dnf with the hosted repository first failed: %v\n%s\nrequests:\n%s", err, out, c.requested())
	}
	later := strings.Split(c.requested(), "\n")[before:]
	var fromHosted bool
	for _, line := range later {
		if strings.Contains(line, "/rpm/"+mirror.Slug+"/Packages/") {
			t.Errorf("dnf asked the mirror for a package file: %s", line)
		}
		if strings.Contains(line, "200 GET /rpm/"+hosted.Slug+"/Packages/vfy-sup-1.0-1.noarch.rpm") {
			fromHosted = true
		}
	}
	if !fromHosted {
		t.Errorf("dnf did not download the package from the hosted repository:\n%s", strings.Join(later, "\n"))
	}
}
