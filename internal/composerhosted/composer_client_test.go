package composerhosted_test

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // the dist shasum Composer verifies is a sha1
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/composerpackage"
)

// composerRun is the result of one real `composer` invocation.
type composerRun struct {
	output   string
	lock     map[string]any
	lockText string
	err      error
}

// composerClient runs the real composer client (the composer:2 container
// image) against a kurra served on all interfaces, so the container reaches it
// as host.docker.internal. It skips when docker or the image is missing; it
// never pulls.
type composerClient struct {
	t    *testing.T
	base string

	mu  sync.Mutex
	log []loggedRequest
}

// loggedRequest is a request the server answered, with its status.
type loggedRequest struct {
	method, path string
	status       int
	ifModified   string
	ifNoneMatch  string
}

// statusRecorder remembers the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// requests returns the requests answered so far for paths ending in suffix.
func (c *composerClient) requests(suffix string) []loggedRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []loggedRequest
	for _, r := range c.log {
		if strings.HasSuffix(r.path, suffix) {
			out = append(out, r)
		}
	}
	return out
}

func newComposerClient(t *testing.T, e *env) (*composerClient, http.Handler) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "image", "inspect", "composer:2").Run(); err != nil {
		t.Skip("the composer:2 image is not available locally")
	}

	var router http.Handler
	client := &composerClient{t: t}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		router.ServeHTTP(rec, r)
		client.mu.Lock()
		client.log = append(client.log, loggedRequest{
			method: r.Method, path: r.URL.Path, status: rec.status,
			ifModified: r.Header.Get("If-Modified-Since"), ifNoneMatch: r.Header.Get("If-None-Match"),
		})
		client.mu.Unlock()
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	client.base = fmt.Sprintf("http://host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	e.deps.BaseURL = client.base
	e.handler.BaseURL = client.base
	router = e.router()
	return client, router
}

// project is what runProject does in a fresh container.
type project struct {
	// repositories are the project's repositories, in order.
	repositories []any
	require      map[string]string
	stability    string
	// auth is the COMPOSER_AUTH document.
	auth map[string]any
	// lock, when set, is written as composer.lock before the script runs.
	lock string
	// script is what runs after composer.json is written.
	script string
}

// hostedRepo is the project repository entry for a registry of kurra.
func (c *composerClient) hostedRepo(slug string) map[string]any {
	return map[string]any{"type": "composer", "url": c.base + "/composer/" + slug}
}

// basicAuth is COMPOSER_AUTH with http-basic credentials for kurra's host.
func (c *composerClient) basicAuth(token string) map[string]any {
	host := strings.TrimPrefix(c.base, "http://")
	return map[string]any{"http-basic": map[string]any{host: map[string]string{"username": "token", "password": token}}}
}

// bearerAuth is COMPOSER_AUTH with a bearer token for kurra's host.
func (c *composerClient) bearerAuth(token string) map[string]any {
	host := strings.TrimPrefix(c.base, "http://")
	return map[string]any{"bearer": map[string]string{host: token}}
}

// runProject writes the project into a fresh container and runs its script.
// The script's output follows; when it leaves a composer.lock, it is printed
// after "---LOCK---" and parsed.
func (c *composerClient) runProject(p project) composerRun {
	c.t.Helper()
	stability := p.stability
	if stability == "" {
		stability = "stable"
	}
	doc := map[string]any{
		"repositories":      p.repositories,
		"require":           p.require,
		"config":            map[string]any{"secure-http": false},
		"minimum-stability": stability,
	}
	projectJSON, err := json.Marshal(doc)
	if err != nil {
		c.t.Fatal(err)
	}
	authJSON, _ := json.Marshal(p.auth)
	script := `printf '%s' "$PROJECT_JSON" > composer.json; if [ -n "$LOCK_JSON" ]; then printf '%s' "$LOCK_JSON" > composer.lock; fi; ` +
		p.script + `; code=$?; echo "---LOCK---"; cat composer.lock 2>/dev/null; echo "---FILES---"; find vendor -name '*.php' -path '*acme*' 2>/dev/null; exit $code`
	cmd := exec.Command("docker", "run", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-e", "COMPOSER_ALLOW_SUPERUSER=1", "-e", "COMPOSER_AUTH="+string(authJSON), "-e", "PROJECT_JSON="+string(projectJSON), "-e", "LOCK_JSON="+p.lock,
		"-w", "/tmp", "composer:2", "sh", "-c", script)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		c.t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(3 * time.Minute):
		_ = cmd.Process.Kill()
		c.t.Fatal("composer timed out")
	}
	res := composerRun{output: out.String(), err: runErr}
	if _, after, ok := strings.Cut(res.output, "---LOCK---\n"); ok {
		lockText, _, _ := strings.Cut(after, "---FILES---")
		res.lockText = strings.TrimSpace(lockText)
		_ = json.Unmarshal([]byte(lockText), &res.lock)
	}
	return res
}

// run requires packages from the registry slug with the given token, in a
// fresh container and project. minimumStability is the project's setting.
func (c *composerClient) run(slug, token, minimumStability string, require map[string]string) composerRun {
	c.t.Helper()
	project := map[string]any{
		"repositories":      []any{map[string]any{"type": "composer", "url": c.base + "/composer/" + slug}, map[string]any{"packagist.org": false}},
		"require":           require,
		"config":            map[string]any{"secure-http": false},
		"minimum-stability": minimumStability,
	}
	projectJSON, err := json.Marshal(project)
	if err != nil {
		c.t.Fatal(err)
	}
	host := strings.TrimPrefix(c.base, "http://")
	auth, _ := json.Marshal(map[string]any{"http-basic": map[string]any{host: map[string]string{"username": "token", "password": token}}})

	script := `printf '%s' "$PROJECT_JSON" > composer.json && composer install --no-interaction --no-progress --no-scripts --no-plugins 2>&1; code=$?; echo "---LOCK---"; cat composer.lock 2>/dev/null; echo "---FILES---"; find vendor -name '*.php' -path '*acme*' 2>/dev/null; exit $code`
	cmd := exec.Command("docker", "run", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-e", "COMPOSER_ALLOW_SUPERUSER=1", "-e", "COMPOSER_AUTH="+string(auth), "-e", "PROJECT_JSON="+string(projectJSON),
		"-w", "/tmp", "composer:2", "sh", "-c", script)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		c.t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(3 * time.Minute):
		_ = cmd.Process.Kill()
		c.t.Fatal("composer timed out")
	}

	res := composerRun{output: out.String(), err: runErr}
	if _, after, ok := strings.Cut(res.output, "---LOCK---\n"); ok {
		lockText, _, _ := strings.Cut(after, "---FILES---")
		_ = json.Unmarshal([]byte(lockText), &res.lock)
	}
	return res
}

// lockedPackage returns the composer.lock entry of name.
func (r composerRun) lockedPackage(name string) map[string]any {
	pkgs, _ := r.lock["packages"].([]any)
	for _, p := range pkgs {
		if m, _ := p.(map[string]any); m != nil && m["name"] == name {
			return m
		}
	}
	return nil
}

// A real composer resolves the highest matching tagged version from the
// hosted registry's p2 document, downloads the dist zip from the registry's
// own prefix, verifies its shasum and installs it; a branch version installs
// from the ~dev document; the wrong token is refused; and a package the
// registry does not have is not found anywhere else.
func TestRealComposerClient(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)

		zips := map[string][]byte{}
		for _, v := range []string{"1.0.0", "1.2.0", "1.3.0-beta1", "2.0.0", "dev-main"} {
			z := buildZip(t, zipSpec{
				name: "acme/widgets", dir: "acme-widgets-" + strings.ReplaceAll(v, "/", "-") + "/",
				extra: map[string]any{"autoload": map[string]any{"psr-4": map[string]any{"Acme\\Widgets\\": "src/"}}},
				files: map[string]string{"src/Widget.php": "<?php namespace Acme\\Widgets; class Widget { const V = '" + v + "'; }\n"},
			})
			zips[v] = z
			e.mustUpload(t, router, v, z)
		}

		res := client.run(hostedSlug, "kurra_test", "stable", map[string]string{"acme/widgets": "^1.0"})
		if res.err != nil {
			t.Fatalf("composer install failed: %v\n%s", res.err, res.output)
		}
		t.Logf("composer output:\n%s", res.output)
		locked := res.lockedPackage("acme/widgets")
		if locked == nil {
			t.Fatalf("acme/widgets is not in composer.lock:\n%s", res.output)
		}
		if locked["version"] != "1.2.0" {
			t.Fatalf("locked version = %v, want 1.2.0 (highest stable ^1.0)", locked["version"])
		}
		dist, _ := locked["dist"].(map[string]any)
		ref := composerpackage.Reference(sha256Hex(zips["1.2.0"]))
		wantURL := client.base + "/composer/" + hostedSlug + "/files/acme/widgets/1.2.0/" + ref + ".zip"
		sum := sha1.Sum(zips["1.2.0"]) //nolint:gosec // see the import
		if dist["url"] != wantURL || dist["shasum"] != hex.EncodeToString(sum[:]) || dist["reference"] != ref {
			t.Fatalf("locked dist = %v, want %s with the zip's sha1", dist, wantURL)
		}
		if !strings.Contains(res.output, "Widget.php") {
			t.Fatalf("the package files were not installed:\n%s", res.output)
		}

		// A branch version comes from the ~dev document.
		res = client.run(hostedSlug, "kurra_test", "dev", map[string]string{"acme/widgets": "dev-main"})
		if res.err != nil {
			t.Fatalf("composer install of dev-main failed: %v\n%s", res.err, res.output)
		}
		if locked := res.lockedPackage("acme/widgets"); locked == nil || locked["version"] != "dev-main" {
			t.Fatalf("locked = %v, want dev-main", locked)
		}

		// A wrong token is refused.
		res = client.run(hostedSlug, "wrong-token", "stable", map[string]string{"acme/widgets": "^1.0"})
		if res.err == nil || !strings.Contains(res.output, "401") {
			t.Fatalf("a wrong token: err = %v, output:\n%s; want a 401 failure", res.err, res.output)
		}

		// A package the registry does not hold is not found, with Packagist
		// disabled in the project and no fall-through in kurra.
		res = client.run(hostedSlug, "kurra_test", "stable", map[string]string{"acme/missing": "*"})
		if res.err == nil || !strings.Contains(res.output, "acme/missing") {
			t.Fatalf("a missing package: err = %v, output:\n%s; want a not-found failure", res.err, res.output)
		}
		// An unknown registry slug fails on the packages.json fetch.
		res = client.run("no-such-registry", "kurra_test", "stable", map[string]string{"acme/widgets": "^1.0"})
		if res.err == nil || !strings.Contains(res.output, "404") {
			t.Fatalf("an unknown registry: err = %v, output:\n%s; want a 404 failure", res.err, res.output)
		}
		if got := e.upstreamHits.Load(); got != 0 {
			t.Fatalf("the mirror's upstream got %d requests from a hosted registry's clients", got)
		}
	})
}
