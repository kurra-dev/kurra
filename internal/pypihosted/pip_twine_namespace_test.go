package pypihosted_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The real twine, pip and uv against a hosted registry in strict mode, a
// public name, and the mirror's denial of a name the tenant hosts: what each
// prints is what the documentation quotes.
func TestRealClients_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	c := newPyClient(t)
	e := newEnv(t)
	e.enableNamespace(t)
	var router http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { router.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	e.handler.BaseURL, e.deps.BaseURL = srv.URL, srv.URL
	router = e.router()

	dist := c.buildProject("1.2.3")
	files, _ := filepath.Glob(filepath.Join(dist, "*"))
	twine := func(extra ...string) (string, error) {
		args := []string{"upload", "--non-interactive", "--disable-progress-bar", "--repository-url", srv.URL + "/pypi/main/legacy/", "-u", "__token__", "-p", "kurra_test"}
		return c.run(dist, filepath.Join(c.venv, "bin", "twine"), append(append(args, extra...), files...)...)
	}

	// Strict mode: the name is not reserved.
	// twine prints only the status line unless --verbose asks for the body.
	e.setStrict(t, e.hosted, true)
	out, err := twine()
	t.Logf("twine, strict mode, unreserved name:\n%s", out)
	if err == nil || !strings.Contains(out, "403 Forbidden") {
		t.Fatalf("twine against strict mode: err = %v\n%s", err, out)
	}
	out, err = twine("--verbose")
	t.Logf("twine --verbose, strict mode, unreserved name:\n%s", out)
	if err == nil || !strings.Contains(out, "403 Forbidden") || !strings.Contains(out, "No reservation of this registry covers the project") || !strings.Contains(out, "strict mode") {
		t.Fatalf("twine --verbose against strict mode: err = %v\n%s", err, out)
	}
	e.setStrict(t, e.hosted, false)

	// The guardrail: the name is public on the tenant's mirror.
	e.upstream.setPublic("kurra-demo")
	out, err = twine()
	t.Logf("twine, public name:\n%s", out)
	if err == nil || !strings.Contains(out, "409 Conflict") {
		t.Fatalf("twine against the guardrail: err = %v\n%s", err, out)
	}
	out, err = twine("--verbose")
	t.Logf("twine --verbose, public name:\n%s", out)
	if err == nil || !strings.Contains(out, "409 Conflict") || !strings.Contains(out, "already public") || !strings.Contains(out, "shadow_public_override") {
		t.Fatalf("twine --verbose against the guardrail: err = %v\n%s", err, out)
	}
	if uv, lookErr := exec.LookPath("uv"); lookErr == nil {
		args := append([]string{"publish", "--publish-url", srv.URL + "/pypi/main/legacy/", "--username", "__token__", "--password", "kurra_test"}, files...)
		out, err := c.run(dist, uv, args...)
		t.Logf("uv publish, public name (err=%v):\n%s", err, out)
		if err == nil || !strings.Contains(out, "409") || !strings.Contains(out, "already public") {
			t.Fatalf("uv publish against the guardrail: err = %v\n%s", err, out)
		}
		e.setStrict(t, e.hosted, true)
		out, err = c.run(dist, uv, args...)
		t.Logf("uv publish, strict mode (err=%v):\n%s", err, out)
		if err == nil || !strings.Contains(out, "403") || !strings.Contains(out, "strict mode") {
			t.Fatalf("uv publish against strict mode: err = %v\n%s", err, out)
		}
		e.setStrict(t, e.hosted, false)
	}
	// twine refuses --skip-existing for a repository that is not PyPI, so
	// the 409 is never mistaken for "already uploaded".
	out, err = twine("--skip-existing")
	t.Logf("twine --skip-existing, public name:\n%s", out)
	if err == nil || !strings.Contains(out, "UnsupportedConfiguration") {
		t.Fatalf("twine --skip-existing: err = %v\n%s", err, out)
	}
	if hasProject(t, e, e.hosted, "kurra-demo") || everHostedHas(t, e, "kurra-demo") {
		t.Fatal("a refused twine upload left a project or a record")
	}

	// An administrator accepts the shadowing; the upload goes through.
	if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "pypi", "name": "kurra-demo"}); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	if out, err := twine(); err != nil {
		t.Fatalf("twine after the override: %v\n%s", err, out)
	}

	// The tenant's mirror now refuses the name, whatever the upstream has.
	mirror := "http://__token__:kurra_test@" + strings.TrimPrefix(srv.URL, "http://") + "/pypi/" + e.namespace.mirror.Slug + "/simple/"
	pip := filepath.Join(c.venv, "bin", "pip")
	out, err = c.run(c.home, pip, "install", "--no-cache-dir", "--no-deps", "--index-url", mirror, "--target", filepath.Join(c.home, "site-denied"), "kurra-demo")
	t.Logf("pip install through the mirror:\n%s", out)
	if err == nil || !strings.Contains(out, "No matching distribution found for kurra-demo") {
		t.Fatalf("pip install of a denied name: err = %v\n%s", err, out)
	}
	// Only pip's most verbose level shows the 403 itself.
	out, err = c.run(c.home, pip, "-vvv", "install", "--no-cache-dir", "--no-deps", "--index-url", mirror, "--target", filepath.Join(c.home, "site-denied-v"), "kurra-demo")
	t.Logf("pip -vvv install through the mirror (err=%v):\n%s", err, out)
	if err == nil || !strings.Contains(out, "403") {
		t.Fatalf("pip -vvv install of a denied name: err = %v\n%s", err, out)
	}
	if uv, lookErr := exec.LookPath("uv"); lookErr == nil {
		out, err := c.run(c.home, uv, "pip", "install", "--no-cache", "--no-deps", "--index-url", mirror, "--target", filepath.Join(c.home, "site-uv-denied"), "kurra-demo")
		t.Logf("uv pip install through the mirror (err=%v):\n%s", err, out)
		if err == nil || !strings.Contains(out, "403") {
			t.Fatalf("uv install of a denied name: err = %v\n%s", err, out)
		}
	}

	// The hosted registry itself still serves it.
	hosted := "http://__token__:kurra_test@" + strings.TrimPrefix(srv.URL, "http://") + "/pypi/main/simple/"
	c.mustRun(c.home, pip, "install", "--no-cache-dir", "--no-deps", "--index-url", hosted, "--target", filepath.Join(c.home, "site-hosted"), "kurra-demo==1.2.3")
	if _, err := os.Stat(filepath.Join(c.home, "site-hosted", "kurra_demo.py")); err != nil {
		t.Fatalf("pip installed no module from the hosted registry: %v", err)
	}
}
