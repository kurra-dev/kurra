package npmhosted_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
)

// npmClient runs the real npm binary against a hosted registry served by the
// router, with its own config, cache and home so nothing of the host's npm
// setup is read or changed.
type npmClient struct {
	t    *testing.T
	home string
	rc   string
	// env is added to the client's environment.
	env []string
}

func (c *npmClient) run(dir string, args ...string) (string, error) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "npm", append(args, "--userconfig", c.rc, "--cache", filepath.Join(c.home, "cache"), "--no-update-notifier", "--no-fund", "--no-audit")...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "HOME="+c.home, "npm_config_globalconfig="+filepath.Join(c.home, "globalrc"), "NO_COLOR=1"), c.env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (c *npmClient) mustRun(dir string, args ...string) string {
	c.t.Helper()
	out, err := c.run(dir, args...)
	if err != nil {
		c.t.Fatalf("npm %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The real npm client publishes to, installs from and manages a hosted
// registry under /npm/<slug>/, and a name the registry does not hold is a
// 404 for the client, never answered by a public registry.
func TestHostedRegistries_RealNpmClient(t *testing.T) {
	if testing.Short() {
		t.Skip("skipped with -short")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not installed")
	}

	env := newNpmEnv(t)
	var handler atomic.Pointer[http.Handler]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*handler.Load()).ServeHTTP(w, r) }))
	defer srv.Close()
	env.deps.BaseURL = srv.URL
	env.deps.NpmHosted.(*npmhosted.Handler).BaseURL = srv.URL
	var h http.Handler = api.NewRouter(env.deps)
	handler.Store(&h)

	root := t.TempDir()
	hostPort := strings.TrimPrefix(srv.URL, "http://")
	registry := srv.URL + "/npm/" + hostedSlug + "/"
	rc := filepath.Join(root, "npmrc")
	// An administrator's token: it publishes and unpublishes.
	writeFile(t, rc, "registry="+registry+"\n//"+hostPort+"/npm/"+hostedSlug+"/:_authToken="+tokenAdmin+"\n")
	client := &npmClient{t: t, home: filepath.Join(root, "home"), rc: rc}

	pkgDir := filepath.Join(root, "pkg")
	writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"@acme/widget","version":"1.0.0","main":"index.js"}`)
	writeFile(t, filepath.Join(pkgDir, "index.js"), "module.exports = 1\n")

	client.mustRun(pkgDir, "publish", "--access", "public")

	wantTarball := srv.URL + "/npm/" + hostedSlug + "/@acme/widget/-/widget-1.0.0.tgz"
	if got := strings.TrimSpace(client.mustRun(root, "view", "@acme/widget", "dist.tarball")); got != wantTarball {
		t.Fatalf("npm view dist.tarball = %q, want %q", got, wantTarball)
	}

	// Install from the registry: the lockfile records a prefixed URL.
	app := filepath.Join(root, "app")
	writeFile(t, filepath.Join(app, "package.json"), `{"name":"app","version":"1.0.0","dependencies":{"@acme/widget":"1.0.0"}}`)
	client.mustRun(app, "install")
	if _, err := os.Stat(filepath.Join(app, "node_modules", "@acme", "widget", "index.js")); err != nil {
		t.Fatalf("package not installed: %v", err)
	}
	lock, err := os.ReadFile(filepath.Join(app, "package-lock.json"))
	if err != nil || !strings.Contains(string(lock), wantTarball) {
		t.Fatalf("lockfile does not record %s (err %v):\n%s", wantTarball, err, lock)
	}

	// The same version again is refused.
	if out, err := client.run(pkgDir, "publish", "--access", "public"); err == nil {
		t.Fatalf("duplicate publish succeeded:\n%s", out)
	}

	client.mustRun(root, "dist-tag", "add", "@acme/widget@1.0.0", "beta")
	if out := client.mustRun(root, "dist-tag", "ls", "@acme/widget"); !strings.Contains(out, "beta: 1.0.0") {
		t.Fatalf("dist-tag ls = %q", out)
	}
	client.mustRun(root, "deprecate", "@acme/widget@1.0.0", "use something else")
	if out := client.mustRun(root, "view", "@acme/widget", "deprecated"); !strings.Contains(out, "use something else") {
		t.Fatalf("deprecated = %q", out)
	}

	// Another version, unpublished again while the first remains.
	writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"@acme/widget","version":"1.1.0","main":"index.js"}`)
	client.mustRun(pkgDir, "publish", "--access", "public")
	client.mustRun(root, "unpublish", "@acme/widget@1.1.0", "--force")
	if out := client.mustRun(root, "view", "@acme/widget", "versions"); strings.Contains(out, "1.1.0") || !strings.Contains(out, "1.0.0") {
		t.Fatalf("versions after unpublishing 1.1.0 = %q", out)
	}

	// A name the registry does not hold is not found.
	if out, err := client.run(root, "view", "left-pad"); err == nil || !strings.Contains(out, "404") {
		t.Fatalf("npm view of an unpublished name: err=%v\n%s", err, out)
	}

	client.mustRun(root, "unpublish", "@acme/widget", "--force")
	if out, err := client.run(root, "view", "@acme/widget"); err == nil {
		t.Fatalf("package still viewable after unpublish:\n%s", out)
	}
}
