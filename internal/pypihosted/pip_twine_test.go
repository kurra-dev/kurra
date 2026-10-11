package pypihosted_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pyClient runs the real python tools (twine, pip, uv) against a hosted
// registry served by the router, with its own home, caches and config so
// nothing of the host's setup is read or changed.
type pyClient struct {
	t    *testing.T
	home string
	venv string
}

func (c *pyClient) run(dir string, name string, args ...string) (string, error) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HOME="+c.home,
		"XDG_CACHE_HOME="+filepath.Join(c.home, "cache"),
		"XDG_CONFIG_HOME="+filepath.Join(c.home, "config"),
		"PIP_CONFIG_FILE="+os.DevNull,
		"PIP_DISABLE_PIP_VERSION_CHECK=1",
		"UV_CACHE_DIR="+filepath.Join(c.home, "uv-cache"),
		"NO_COLOR=1",
		"PATH="+filepath.Join(c.venv, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (c *pyClient) mustRun(dir, name string, args ...string) string {
	c.t.Helper()
	out, err := c.run(dir, name, args...)
	if err != nil {
		c.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return out
}

// newPyClient makes a virtualenv with twine, build and setuptools, or skips
// the test when python or the network to install them is not available.
func newPyClient(t *testing.T) *pyClient {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	home := t.TempDir()
	c := &pyClient{t: t, home: home, venv: filepath.Join(home, "venv")}
	if out, err := c.run(home, python, "-m", "venv", c.venv); err != nil {
		t.Skipf("cannot create a virtualenv: %v\n%s", err, out)
	}
	if out, err := c.run(home, filepath.Join(c.venv, "bin", "pip"), "install", "--quiet", "twine", "build", "setuptools"); err != nil {
		t.Skipf("cannot install twine and build (offline?): %v\n%s", err, out)
	}
	return c
}

// buildProject builds an sdist and a wheel of a small project, version
// version, into dir/dist with the real build frontend.
func (c *pyClient) buildProject(version string) string {
	c.t.Helper()
	dir := filepath.Join(c.home, "proj-"+version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		c.t.Fatal(err)
	}
	for path, content := range map[string]string{
		"pyproject.toml": "[build-system]\nrequires = [\"setuptools\"]\nbuild-backend = \"setuptools.build_meta\"\n\n" +
			"[project]\nname = \"kurra-demo\"\nversion = \"" + version + "\"\nrequires-python = \">=3.8\"\ndescription = \"demo\"\n\n" +
			"[tool.setuptools]\npy-modules = [\"kurra_demo\"]\n",
		"kurra_demo.py": "VERSION = \"" + version + "\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0o600); err != nil {
			c.t.Fatal(err)
		}
	}
	c.mustRun(dir, filepath.Join(c.venv, "bin", "python"), "-m", "build", "--no-isolation", "--sdist", "--wheel")
	return filepath.Join(dir, "dist")
}

// The real twine uploads an sdist and a wheel to a hosted registry (and
// uploads them again), and the real pip and uv install them from the index.
func TestRealClients_TwineUploadsAndPipInstalls(t *testing.T) {
	c := newPyClient(t)
	e := newEnv(t)
	var router http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { router.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	e.handler.BaseURL, e.deps.BaseURL = srv.URL, srv.URL
	router = e.router()

	dist := c.buildProject("1.2.3")
	files, _ := filepath.Glob(filepath.Join(dist, "*"))
	if len(files) != 2 {
		t.Fatalf("built %v, want an sdist and a wheel", files)
	}

	twine := func() (string, error) {
		args := []string{"upload", "--non-interactive", "--disable-progress-bar", "--repository-url", srv.URL + "/pypi/main/legacy/", "-u", "__token__", "-p", "kurra_test"}
		return c.run(dist, filepath.Join(c.venv, "bin", "twine"), append(args, files...)...)
	}
	if out, err := twine(); err != nil {
		t.Fatalf("twine upload: %v\n%s", err, out)
	}
	// Uploading the same files again is a no-op that succeeds (twine refuses
	// --skip-existing for repositories other than PyPI, so this is how a CI
	// re-run looks).
	if out, err := twine(); err != nil {
		t.Fatalf("second twine upload: %v\n%s", err, out)
	}

	indexURL := "http://__token__:kurra_test@" + strings.TrimPrefix(srv.URL, "http://") + "/pypi/main/simple/"
	target := filepath.Join(c.home, "site-pip")
	out := c.mustRun(c.home, filepath.Join(c.venv, "bin", "pip"), "install", "--no-cache-dir", "--no-deps", "--index-url", indexURL, "--target", target, "kurra-demo==1.2.3")
	if !strings.Contains(out, "Successfully installed kurra_demo-1.2.3") && !strings.Contains(out, "Successfully installed kurra-demo-1.2.3") {
		t.Fatalf("pip install output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(target, "kurra_demo.py")); err != nil {
		t.Fatalf("pip installed no module: %v", err)
	}

	// pip can also install the sdist (no wheel preferred), which exercises
	// the file route with the sdist's hash.
	if out, err := c.run(c.home, filepath.Join(c.venv, "bin", "pip"), "install", "--no-cache-dir", "--no-deps", "--no-build-isolation", "--no-binary", "kurra-demo", "--index-url", indexURL, "--target", filepath.Join(c.home, "site-sdist"), "kurra-demo==1.2.3"); err != nil {
		t.Fatalf("pip install of the sdist: %v\n%s", err, out)
	}

	if uv, err := exec.LookPath("uv"); err == nil {
		out, err := c.run(c.home, uv, "pip", "install", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, "site-uv"), "kurra-demo==1.2.3")
		if err != nil {
			t.Fatalf("uv pip install: %v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(c.home, "site-uv", "kurra_demo.py")); err != nil {
			t.Fatalf("uv installed no module: %v\n%s", err, out)
		}
	}

	// uv publish uploads too, and a re-run succeeds.
	if uv, err := exec.LookPath("uv"); err == nil {
		dist2 := c.buildProject("1.2.4")
		files2, _ := filepath.Glob(filepath.Join(dist2, "*"))
		publish := func() {
			t.Helper()
			args := append([]string{"publish", "--publish-url", srv.URL + "/pypi/main/legacy/", "--username", "__token__", "--password", "kurra_test"}, files2...)
			if out, err := c.run(dist2, uv, args...); err != nil {
				t.Fatalf("uv publish: %v\n%s", err, out)
			}
		}
		publish()
		publish()
		c.mustRun(c.home, filepath.Join(c.venv, "bin", "pip"), "install", "--no-cache-dir", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, "site-124"), "kurra-demo==1.2.4")
	}

	// A removed release is gone for the clients at once.
	pinned := func(target string) (string, error) {
		return c.run(c.home, filepath.Join(c.venv, "bin", "pip"), "install", "--no-cache-dir", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, target), "kurra-demo==1.2.3")
	}
	removeRelease(t, e, "kurra-demo", "1.2.3")
	if out, err := pinned("site-gone"); err == nil {
		t.Fatalf("pip installed a removed release:\n%s", out)
	} else if !strings.Contains(out, "No matching distribution") {
		t.Fatalf("pip's failure for a removed release:\n%s", out)
	}
	uvPinned := func(target string) (string, error) {
		uv, err := exec.LookPath("uv")
		if err != nil {
			return "", nil
		}
		return c.run(c.home, uv, "pip", "install", "--no-cache", "--no-deps", "--index-url", indexURL, "--target", filepath.Join(c.home, target), "kurra-demo==1.2.3")
	}
	_, uvErr := exec.LookPath("uv")
	if out, err := uvPinned("uv-gone"); uvErr == nil && err == nil {
		t.Fatalf("uv installed a removed release:\n%s", out)
	}
	// The removed file's route is a 404 for a client that holds its URL (a
	// lockfile), not a fall-through to a public index.
	locked := "/pypi/main/files/kurra-demo/" + filepath.Base(files[0])
	if rec := get(router, locked, "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("locked URL of a removed file: status = %d, want 404", rec.Code)
	}

	// Restore makes the pin install again; a purge ends it for good.
	restoreURL := e.pkgURL("kurra-demo", "1.2.3", "restore")
	if rec := adminPost(router, restoreURL, tokenAdmin, ""); rec.Code != http.StatusOK {
		t.Fatalf("restore: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if out, err := pinned("site-restored"); err != nil {
		t.Fatalf("pip install after the restore: %v\n%s", err, out)
	}
	if out, err := uvPinned("uv-restored"); err != nil {
		t.Fatalf("uv install after the restore: %v\n%s", err, out)
	}
	removeRelease(t, e, "kurra-demo", "1.2.3")
	if rec := adminPost(router, e.pkgURL("kurra-demo", "1.2.3", "purge"), tokenAdmin, ""); rec.Code != http.StatusOK {
		t.Fatalf("purge: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if out, err := pinned("site-purged"); err == nil {
		t.Fatalf("pip installed a purged release:\n%s", out)
	}
	if rec := adminPost(router, restoreURL, tokenAdmin, ""); rec.Code != http.StatusConflict {
		t.Fatalf("restore after the purge: status = %d, want 409", rec.Code)
	}
	if e.upstreamHits.Load() != 0 {
		t.Fatalf("upstream received %d requests, want 0", e.upstreamHits.Load())
	}
}
