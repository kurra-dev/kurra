package rubygemshosted_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// rubyRun runs the real gem and bundle clients against a kurra router served
// over HTTP, with an isolated HOME and GEM_HOME so the invoking user's own
// credentials, configuration and gems are never read or written.
type rubyRun struct {
	t     *testing.T
	home  string
	base  string // the registry URL, without credentials
	token string

	mu       sync.Mutex
	requests []clientRequest
}

func newRubyRun(t *testing.T, e *env, slug string) *rubyRun {
	t.Helper()
	for _, bin := range []string{"gem", "bundle"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed", bin)
		}
	}
	// An administrator, who may yank as well as push.
	r := &rubyRun{t: t, home: t.TempDir(), token: tokenAdmin}
	router := e.router()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		router.ServeHTTP(rec, req)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, clientRequest{
			method: req.Method, path: strings.TrimPrefix(req.URL.Path, "/rubygems/"+slug), status: rec.status,
			rangeHeader: req.Header.Get("Range"), ifNoneMatch: req.Header.Get("If-None-Match"),
		})
	}))
	t.Cleanup(srv.Close)
	r.base = srv.URL + "/rubygems/" + slug
	return r
}

// clientRequest is one request a real client made.
type clientRequest struct {
	method, path, rangeHeader, ifNoneMatch string
	status                                 int
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// requestsSince returns the requests logged after the first n.
func (r *rubyRun) requestsSince(n int) []clientRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]clientRequest(nil), r.requests[n:]...)
}

func (r *rubyRun) requestCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

func (r *rubyRun) cmd(dir string, name string, args ...string) (string, error) {
	r.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + r.home,
		"GEM_HOME=" + filepath.Join(r.home, "gems"),
		"BUNDLE_USER_HOME=" + filepath.Join(r.home, ".bundle-user"),
		"GEM_HOST_API_KEY=" + r.token,
		"NO_PROXY=127.0.0.1",
		"LANG=C.UTF-8",
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(3 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), os.ErrDeadlineExceeded
	}
}

func (r *rubyRun) must(dir, name string, args ...string) string {
	r.t.Helper()
	out, err := r.cmd(dir, name, args...)
	if err != nil {
		r.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return out
}

// writeGem writes a gemspec and a library file into dir and builds the gem
// with `gem build`.
func (r *rubyRun) buildGem(dir, name, version, dependency string) string {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		r.t.Fatal(err)
	}
	lib := strings.ReplaceAll(name, "-", "_")
	write := func(path, body string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	write("lib/"+lib+".rb", "module "+strings.ReplaceAll(strings.Title(lib), "_", "")+"; VERSION = '"+version+"'; end\n") //nolint:staticcheck // strings.Title is fine for ASCII test names
	spec := "Gem::Specification.new do |s|\n  s.name = '" + name + "'\n  s.version = '" + version + "'\n  s.summary = 'kurra test gem'\n  s.authors = ['kurra']\n  s.files = ['lib/" + lib + ".rb']\n  s.required_ruby_version = '>= 2.7'\n"
	if dependency != "" {
		spec += "  s.add_dependency '" + dependency + "', '>= 1.0'\n"
	}
	spec += "end\n"
	write(name+".gemspec", spec)
	r.must(dir, "gem", "build", name+".gemspec")
	return filepath.Join(dir, name+"-"+version+".gem")
}

// install runs bundler against the registry into a fresh path and returns
// the installed gem directories.
func (r *rubyRun) install(name, version string) (string, error) {
	r.t.Helper()
	dir := r.t.TempDir()
	src := strings.Replace(r.base, "http://", "http://x:"+r.token+"@", 1)
	gemfile := "source '" + src + "'\ngem '" + name + "', '" + version + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "Gemfile"), []byte(gemfile), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.must(dir, "bundle", "config", "set", "--local", "path", filepath.Join(dir, "vendor"))
	return r.cmd(dir, "bundle", "install")
}

// The real gem and bundler clients push gems to a hosted registry, resolve one
// from the registry together with its dependency, are refused a duplicate, are
// refused an unknown registry, and can no longer install a yanked version.
func TestRealClients_PushInstallYank(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		r := newRubyRun(t, e, hostedSlug)
		work := t.TempDir()

		dep := r.buildGem(filepath.Join(work, "dep"), "kurra-dep", "1.2.0", "")
		main := r.buildGem(filepath.Join(work, "main"), "kurra-real", "2.0.0", "kurra-dep")
		for _, gem := range []string{dep, main} {
			out := r.must(work, "gem", "push", gem, "--host", r.base)
			if !strings.Contains(out, "Successfully registered gem") {
				t.Fatalf("gem push output = %q", out)
			}
		}

		out, err := r.install("kurra-real", "2.0.0")
		if err != nil {
			t.Fatalf("bundle install from the hosted registry: %v\n%s", err, out)
		}
		for _, want := range []string{"Installing kurra-real 2.0.0", "Installing kurra-dep 1.2.0"} {
			if !strings.Contains(out, want) {
				t.Errorf("bundle install output lacks %q:\n%s", want, out)
			}
		}

		// The same version again.
		out, err = r.cmd(work, "gem", "push", main, "--host", r.base)
		if err == nil || !strings.Contains(out, "Repushing of gem versions is not allowed") {
			t.Fatalf("a repush: err = %v, output = %q; want the refusal gem prints", err, out)
		}

		// An unknown registry.
		out, err = r.cmd(work, "gem", "push", main, "--host", strings.Replace(r.base, "/"+hostedSlug, "/no-such-registry", 1))
		if err == nil || !strings.Contains(out, "registry not found") {
			t.Fatalf("a push to an unknown registry: err = %v, output = %q; want the registry-not-found message", err, out)
		}

		// A gem the registry does not have is a miss, not a fetch from rubygems.org.
		before := e.upstreamHits.Load()
		if out, err = r.install("rake", "13.0.0"); err == nil {
			t.Fatalf("bundler found rake in a hosted registry:\n%s", out)
		}
		if e.upstreamHits.Load() != before {
			t.Errorf("a hosted registry reached the upstream")
		}

		// A token that may publish but not delete cannot yank.
		r.token = "kurra_test"
		out = r.must(work, "gem", "yank", "kurra-real", "-v", "2.0.0", "--host", r.base)
		if !strings.Contains(out, string(rbac.PermissionRubyGemsDelete)) {
			t.Errorf("gem yank with a publish-only token: output = %q", out)
		}
		r.token = tokenAdmin

		// Yanked: a fresh install no longer finds it.
		out = r.must(work, "gem", "yank", "kurra-real", "-v", "2.0.0", "--host", r.base)
		if !strings.Contains(out, "Successfully yanked") {
			t.Errorf("gem yank output = %q", out)
		}
		if out, err := r.install("kurra-real", "2.0.0"); err == nil {
			t.Fatalf("bundler installed a yanked gem:\n%s", out)
		}
	})
}

// Bundler keeps a local copy of the compact index and asks for ranges of it.
// The registry's documents are rebuilt on every read (a yank removes a line),
// so a new version and a yank must both reach a client that holds an older
// copy.
func TestRealClients_BundlerRefreshesItsCachedIndex(t *testing.T) {
	e := newEnv(t)
	r := newRubyRun(t, e, hostedSlug)
	work := t.TempDir()
	push := func(version string) {
		gem := r.buildGem(filepath.Join(work, version), "kurra-cached", version, "")
		r.must(work, "gem", "push", gem, "--host", r.base)
	}

	project := t.TempDir()
	src := strings.Replace(r.base, "http://", "http://x:"+r.token+"@", 1)
	if err := os.WriteFile(filepath.Join(project, "Gemfile"), []byte("source '"+src+"'\ngem 'kurra-cached'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.must(project, "bundle", "config", "set", "--local", "path", filepath.Join(project, "vendor"))

	push("1.0.0")
	if out := r.must(project, "bundle", "install"); !strings.Contains(out, "Installing kurra-cached 1.0.0") {
		t.Fatalf("first install:\n%s", out)
	}
	push("1.1.0")
	if out := r.must(project, "bundle", "update", "kurra-cached"); !strings.Contains(out, "Installing kurra-cached 1.1.0") {
		t.Fatalf("update after a new version:\n%s", out)
	}
	r.must(work, "gem", "yank", "kurra-cached", "-v", "1.1.0", "--host", r.base)
	// A second project shares Bundler's index cache but has no gem installed,
	// so the yanked version can only come back through a stale index.
	second := t.TempDir()
	if err := os.WriteFile(filepath.Join(second, "Gemfile"), []byte("source '"+src+"'\ngem 'kurra-cached'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.must(second, "bundle", "config", "set", "--local", "path", filepath.Join(second, "vendor"))
	if out := r.must(second, "bundle", "install"); !strings.Contains(out, "Installing kurra-cached 1.0.0") || strings.Contains(out, "1.1.0") {
		t.Fatalf("install after a yank should settle on 1.0.0:\n%s", out)
	}
}

// gem install from a hosted registry fails, for lack of the Marshal gemspec it
// reads, instead of reaching for rubygems.org.
func TestRealClients_GemInstallIsRefusedClearly(t *testing.T) {
	e := newEnv(t)
	r := newRubyRun(t, e, hostedSlug)
	work := t.TempDir()
	gem := r.buildGem(filepath.Join(work, "g"), "kurra-legacy", "1.0.0", "")
	r.must(work, "gem", "push", gem, "--host", r.base)

	src := strings.Replace(r.base, "http://", "http://x:"+r.token+"@", 1)
	out, err := r.cmd(work, "gem", "install", "kurra-legacy", "--clear-sources", "--source", src, "--no-document")
	t.Logf("gem install output: %s", out)
	if err == nil {
		t.Skip("this gem client installed from the compact index; nothing to refuse")
	}
	if e.upstreamHits.Load() != 0 {
		t.Errorf("gem install reached rubygems.org")
	}
	// With HEAD answered on /versions, gem takes the compact index and stops at
	// the gemspec it reads through the Marshal route, instead of falling back
	// to the legacy specs.
	var head, quick, specs bool
	for _, q := range r.requestsSince(0) {
		head = head || (q.method == http.MethodHead && q.path == "/versions" && q.status == http.StatusOK)
		quick = quick || (strings.HasPrefix(q.path, "/quick/Marshal.4.8/") && q.status == http.StatusNotFound)
		specs = specs || strings.HasPrefix(q.path, "/specs.4.8")
	}
	if !head || !quick || specs {
		t.Errorf("gem install requests: HEAD /versions 200 = %v, quick/ 404 = %v, legacy specs requested = %v\n%s", head, quick, specs, describe(r.requestsSince(0)))
	}
}
