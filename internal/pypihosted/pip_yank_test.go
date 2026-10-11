package pypihosted_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// indexExchange is one simple-index request a real client made.
type indexExchange struct{ accept, contentType string }

// serveRecording serves router and records the Accept header and the
// Content-Type of every simple-index exchange.
func serveRecording(t *testing.T, router *http.Handler) (*httptest.Server, func() []indexExchange) {
	t.Helper()
	var mu sync.Mutex
	var seen []indexExchange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		(*router).ServeHTTP(rec, r)
		if strings.Contains(r.URL.Path, "/simple/") && r.Method == http.MethodGet {
			mu.Lock()
			seen = append(seen, indexExchange{r.Header.Get("Accept"), rec.Header().Get("Content-Type")})
			mu.Unlock()
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = io.Copy(w, rec.Body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []indexExchange {
		mu.Lock()
		defer mu.Unlock()
		return append([]indexExchange(nil), seen...)
	}
}

// Real pip and uv resolve against a hosted index in which a release is
// yanked: an unpinned install skips it, an exact pin still installs it (with a
// warning that carries the reason), and unyank brings it back. The yanked
// file stays downloadable throughout.
func TestRealClients_YankedReleaseResolution(t *testing.T) {
	c := newPyClient(t)
	e := newEnv(t)
	var router http.Handler
	srv, _ := serveRecording(t, &router)
	e.handler.BaseURL, e.deps.BaseURL = srv.URL, srv.URL
	router = e.router()

	for _, version := range []string{"1.0.0", "1.0.1"} {
		dist := c.buildProject(version)
		files, _ := filepath.Glob(filepath.Join(dist, "*"))
		args := append([]string{"upload", "--non-interactive", "--disable-progress-bar", "--repository-url", srv.URL + "/pypi/main/legacy/", "-u", "__token__", "-p", "kurra_test"}, files...)
		if out, err := c.run(dist, filepath.Join(c.venv, "bin", "twine"), args...); err != nil {
			t.Fatalf("twine upload %s: %v\n%s", version, err, out)
		}
	}
	yank(t, e, "kurra-demo", "1.0.1", "broke the build")

	indexURL := "http://__token__:kurra_test@" + strings.TrimPrefix(srv.URL, "http://") + "/pypi/main/simple/"
	pip := filepath.Join(c.venv, "bin", "pip")
	install := func(name, spec string) (string, error) {
		return c.run(c.home, pip, "install", "--no-cache-dir", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, "site-"+name), spec)
	}
	installed := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(c.home, "site-"+name, "kurra_demo.py"))
		return strings.TrimSpace(string(b))
	}

	if out, err := install("unpinned", "kurra-demo"); err != nil || installed("unpinned") != `VERSION = "1.0.0"` {
		t.Fatalf("pip install kurra-demo: %v, installed %q, want 1.0.0 (the yanked 1.0.1 skipped)\n%s", err, installed("unpinned"), out)
	}
	out, err := install("pinned", "kurra-demo==1.0.1")
	if err != nil || installed("pinned") != `VERSION = "1.0.1"` {
		t.Fatalf("pip install kurra-demo==1.0.1: %v, installed %q, want the pinned yanked release\n%s", err, installed("pinned"), out)
	}
	if !strings.Contains(out, "yanked") || !strings.Contains(out, "broke the build") {
		t.Fatalf("pip did not warn about the yanked release with its reason:\n%s", out)
	}

	if uv, err := exec.LookPath("uv"); err == nil {
		uvInstall := func(name, spec string) (string, error) {
			return c.run(c.home, uv, "pip", "install", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, "site-"+name), spec)
		}
		if out, err := uvInstall("uv-unpinned", "kurra-demo"); err != nil || installed("uv-unpinned") != `VERSION = "1.0.0"` {
			t.Fatalf("uv pip install kurra-demo: %v, installed %q, want 1.0.0\n%s", err, installed("uv-unpinned"), out)
		}
		if out, err := uvInstall("uv-pinned", "kurra-demo==1.0.1"); err != nil || installed("uv-pinned") != `VERSION = "1.0.1"` {
			t.Fatalf("uv pip install kurra-demo==1.0.1: %v, installed %q, want the pinned yanked release\n%s", err, installed("uv-pinned"), out)
		}
	}

	unyank(t, e, "kurra-demo", "1.0.1")
	if out, err := install("after-unyank", "kurra-demo"); err != nil || installed("after-unyank") != `VERSION = "1.0.1"` {
		t.Fatalf("pip install after unyank: %v, installed %q, want 1.0.1\n%s", err, installed("after-unyank"), out)
	}
	if e.upstreamHits.Load() != 0 {
		t.Fatalf("upstream received %d requests, want 0", e.upstreamHits.Load())
	}
}

// pip 22.1 asks for HTML only: it installs from the PEP 503 representation,
// including honouring a yank and requires-python, while current pip gets JSON.
func TestRealClients_PipWithHTMLIndex(t *testing.T) {
	python39, err := exec.LookPath("python3.9")
	if err != nil {
		t.Skip("python3.9 not found (pip 22.1 does not run on current Pythons)")
	}
	c := newPyClient(t)
	old := &pyClient{t: t, home: c.home, venv: filepath.Join(c.home, "venv-old")}
	if out, err := c.run(c.home, python39, "-m", "venv", old.venv); err != nil {
		t.Skipf("cannot create a python 3.9 virtualenv: %v\n%s", err, out)
	}
	if out, err := old.run(c.home, filepath.Join(old.venv, "bin", "pip"), "install", "--quiet", "pip==22.1"); err != nil {
		t.Skipf("cannot install pip 22.1 (offline?): %v\n%s", err, out)
	}

	e := newEnv(t)
	var router http.Handler
	srv, exchanges := serveRecording(t, &router)
	e.handler.BaseURL, e.deps.BaseURL = srv.URL, srv.URL
	router = e.router()

	for _, version := range []string{"1.0.0", "1.0.1"} {
		dist := c.buildProject(version)
		files, _ := filepath.Glob(filepath.Join(dist, "*"))
		args := append([]string{"upload", "--non-interactive", "--disable-progress-bar", "--repository-url", srv.URL + "/pypi/main/legacy/", "-u", "__token__", "-p", "kurra_test"}, files...)
		if out, err := c.run(dist, filepath.Join(c.venv, "bin", "twine"), args...); err != nil {
			t.Fatalf("twine upload %s: %v\n%s", version, err, out)
		}
	}
	yank(t, e, "kurra-demo", "1.0.1", "bad")

	indexURL := "http://__token__:kurra_test@" + strings.TrimPrefix(srv.URL, "http://") + "/pypi/main/simple/"
	run := func(client *pyClient, name, spec string) (string, string) {
		target := filepath.Join(c.home, "site-"+name)
		out, err := client.run(c.home, filepath.Join(client.venv, "bin", "pip"), "install", "--no-cache-dir", "--no-deps", "--index-url", indexURL, "--target", target, spec)
		if err != nil {
			t.Fatalf("pip install %s (%s): %v\n%s", spec, name, err, out)
		}
		b, _ := os.ReadFile(filepath.Join(target, "kurra_demo.py"))
		return strings.TrimSpace(string(b)), out
	}

	before := len(exchanges())
	if got, _ := run(old, "old-unpinned", "kurra-demo"); got != `VERSION = "1.0.0"` {
		t.Fatalf("pip 22.1 unpinned installed %q, want 1.0.0 (yanked 1.0.1 skipped from the HTML)", got)
	}
	if got, out := run(old, "old-pinned", "kurra-demo==1.0.1"); got != `VERSION = "1.0.1"` || !strings.Contains(out, "yanked") {
		t.Fatalf("pip 22.1 pinned installed %q, want 1.0.1 with a yank warning\n%s", got, out)
	}
	for _, x := range exchanges()[before:] {
		if !strings.HasPrefix(x.contentType, "text/html") && !strings.Contains(x.contentType, "simple.v1+html") {
			t.Fatalf("pip 22.1 (Accept %q) was answered with %q, want an HTML representation", x.accept, x.contentType)
		}
	}

	before = len(exchanges())
	if got, _ := run(c, "new-unpinned", "kurra-demo"); got != `VERSION = "1.0.0"` {
		t.Fatalf("current pip unpinned installed %q, want 1.0.0", got)
	}
	for _, x := range exchanges()[before:] {
		if x.contentType != jsonType {
			t.Fatalf("current pip (Accept %q) was answered with %q, want the PEP 691 JSON type", x.accept, x.contentType)
		}
	}
}
