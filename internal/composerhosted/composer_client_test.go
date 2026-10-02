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
	"testing"
	"time"
)

// composerRun is the result of one real `composer` invocation.
type composerRun struct {
	output string
	lock   map[string]any
	err    error
}

// composerClient runs the real composer client (the composer:2 container
// image) against a kurra served on all interfaces, so the container reaches it
// as host.docker.internal. It skips when docker or the image is missing; it
// never pulls.
type composerClient struct {
	t    *testing.T
	base string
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
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { router.ServeHTTP(w, r) }))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	base := fmt.Sprintf("http://host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	e.deps.BaseURL = base
	e.handler.BaseURL = base
	router = e.router()
	return &composerClient{t: t, base: base}, router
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

		res := client.run(hostedSlug, "cg_test", "stable", map[string]string{"acme/widgets": "^1.0"})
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
		wantURL := client.base + "/composer/" + hostedSlug + "/files/acme/widgets/1.2.0.zip"
		sum := sha1.Sum(zips["1.2.0"]) //nolint:gosec // see the import
		if dist["url"] != wantURL || dist["shasum"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("locked dist = %v, want %s with the zip's sha1", dist, wantURL)
		}
		if !strings.Contains(res.output, "Widget.php") {
			t.Fatalf("the package files were not installed:\n%s", res.output)
		}

		// A branch version comes from the ~dev document.
		res = client.run(hostedSlug, "cg_test", "dev", map[string]string{"acme/widgets": "dev-main"})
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
		res = client.run(hostedSlug, "cg_test", "stable", map[string]string{"acme/missing": "*"})
		if res.err == nil || !strings.Contains(res.output, "acme/missing") {
			t.Fatalf("a missing package: err = %v, output:\n%s; want a not-found failure", res.err, res.output)
		}
		// An unknown registry slug fails on the packages.json fetch.
		res = client.run("no-such-registry", "cg_test", "stable", map[string]string{"acme/widgets": "^1.0"})
		if res.err == nil || !strings.Contains(res.output, "404") {
			t.Fatalf("an unknown registry: err = %v, output:\n%s; want a 404 failure", res.err, res.output)
		}
		if got := e.upstreamHits.Load(); got != 0 {
			t.Fatalf("the mirror's upstream got %d requests from a hosted registry's clients", got)
		}
	})
}
