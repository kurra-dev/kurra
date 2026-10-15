package cargohosted_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// cargoRun runs the real cargo client in dir against the registry at
// registryURL with an isolated CARGO_HOME, so the invoking user's own
// credentials and configuration are never read or written.
type cargoRun struct {
	t           *testing.T
	home        string
	registryURL string
	token       string
}

func newCargoRun(t *testing.T, registryURL, token string) *cargoRun {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not installed")
	}
	return &cargoRun{t: t, home: t.TempDir(), registryURL: registryURL, token: token}
}

func (c *cargoRun) cmd(dir string, args ...string) (string, error) {
	c.t.Helper()
	cmd := exec.Command("cargo", args...)
	cmd.Dir = dir
	home, _ := os.UserHomeDir()
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + c.home,
		"CARGO_HOME=" + c.home,
		"CARGO_TARGET_DIR=" + filepath.Join(c.home, "target"),
		"CARGO_NET_RETRY=0",
		"CARGO_TERM_COLOR=never",
		"CARGO_REGISTRIES_KURRA_INDEX=sparse+" + c.registryURL + "/",
		"CARGO_REGISTRIES_KURRA_TOKEN=" + c.token,
		"CARGO_REGISTRIES_KURRA_CREDENTIAL_PROVIDER=cargo:token",
	}
	// A rustup-managed cargo finds its toolchain through RUSTUP_HOME, which
	// defaults to a directory under the real home.
	if rh := os.Getenv("RUSTUP_HOME"); rh != "" {
		env = append(env, "RUSTUP_HOME="+rh)
	} else if home != "" {
		env = append(env, "RUSTUP_HOME="+filepath.Join(home, ".rustup"))
	}
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(3 * time.Minute):
		_ = cmd.Process.Kill()
		return out.String(), os.ErrDeadlineExceeded
	}
}

func (c *cargoRun) must(dir string, args ...string) string {
	c.t.Helper()
	out, err := c.cmd(dir, args...)
	if err != nil {
		c.t.Fatalf("cargo %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// startServer serves e's router over HTTP, with the registry's public URL
// pointing at the server itself, as a real client needs.
func startServer(t *testing.T, e *env) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	e.deps.BaseURL = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = e.router()
	srv.Start()
	t.Cleanup(srv.Close)
	return e.deps.BaseURL
}

// The real cargo client publishes to a hosted registry, resolves and builds
// from it (including a crate that depends on another under a renamed name
// through a `dep:` feature, which only resolves when the index names the
// dependency the way the index format wants), yanks and unyanks, and is told
// the duplicate publish is refused.
func TestRealCargo_PublishResolveBuildAndYank(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base := startServer(t, e)
		run := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test")
		work := t.TempDir()

		// A depends on nothing.
		a := filepath.Join(work, "a")
		writeFiles(t, a, map[string]string{
			"Cargo.toml": "[package]\nname = \"kurra-real-a\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"a\"\nlicense = \"MIT\"\n",
			"src/lib.rs": "pub fn a() -> u32 { 1 }\n",
		})
		run.must(a, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")

		// B depends on A under another name, behind a dep: feature.
		b := filepath.Join(work, "b")
		writeFiles(t, b, map[string]string{
			"Cargo.toml": "[package]\nname = \"kurra-real-b\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"b\"\nlicense = \"MIT\"\n\n" +
				"[dependencies]\nrenamed-a = { package = \"kurra-real-a\", version = \"0.1\", registry = \"kurra\", optional = true }\n\n" +
				"[features]\nextra = [\"dep:renamed-a\"]\n",
			"src/lib.rs": "#[cfg(feature = \"extra\")]\npub fn b() -> u32 { renamed_a::a() + 1 }\n#[cfg(not(feature = \"extra\"))]\npub fn b() -> u32 { 1 }\n",
		})
		run.must(b, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")

		// The index names the renamed dependency the way cargo reads it.
		rec := get(e.router(), hostedURL+"/ku/rr/kurra-real-b", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), `"name":"renamed-a"`) || !strings.Contains(rec.Body.String(), `"package":"kurra-real-a"`) {
			t.Fatalf("index line of kurra-real-b = %s", rec.Body.String())
		}

		// A consumer resolves, downloads and builds B with the feature.
		c := filepath.Join(work, "c")
		writeFiles(t, c, map[string]string{
			"Cargo.toml": "[package]\nname = \"consumer\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" +
				"[dependencies]\nkurra-real-b = { version = \"0.1\", registry = \"kurra\", features = [\"extra\"] }\n",
			"src/main.rs": "fn main() { println!(\"{}\", kurra_real_b::b()); }\n",
		})
		run.must(c, "build")
		if out := run.must(c, "run", "--quiet"); strings.TrimSpace(out) != "2" {
			t.Fatalf("consumer printed %q, want 2", out)
		}

		// Publishing the same version again is refused, with cargo printing
		// the registry's message.
		out, err := run.cmd(a, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")
		if err == nil {
			t.Fatalf("a duplicate publish succeeded:\n%s", out)
		}
		if !strings.Contains(out, "already uploaded") && !strings.Contains(out, "already exists") {
			t.Fatalf("cargo did not show the registry's message:\n%s", out)
		}

		// Yank and unyank through the client, which need cargo:delete.
		if out, err := run.cmd(a, "yank", "kurra-real-a@0.1.0", "--registry", "kurra"); err == nil || !strings.Contains(out, string(rbac.PermissionCargoDelete)) {
			t.Fatalf("yank with a publish-only token: err = %v\n%s", err, out)
		}
		run = newCargoRun(t, base+"/cargo/"+hostedSlug, tokenAdmin)
		run.must(a, "yank", "kurra-real-a@0.1.0", "--registry", "kurra")
		rec = get(e.router(), hostedURL+"/ku/rr/kurra-real-a", "kurra_test")
		if !strings.Contains(rec.Body.String(), `"yanked":true`) {
			t.Fatalf("index after yank = %s", rec.Body.String())
		}
		run.must(a, "yank", "--undo", "kurra-real-a@0.1.0", "--registry", "kurra")
		rec = get(e.router(), hostedURL+"/ku/rr/kurra-real-a", "kurra_test")
		if !strings.Contains(rec.Body.String(), `"yanked":false`) {
			t.Fatalf("index after unyank = %s", rec.Body.String())
		}
		if t.Failed() {
			return
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", e.upstreamHits.Load())
		}
	})
}

// statusWriter records the status a handler answered.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// startRecordingServer is startServer that also logs "METHOD path status" of
// every request.
func startRecordingServer(t *testing.T, e *env) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var log []string
	srv := httptest.NewUnstartedServer(nil)
	e.deps.BaseURL = "http://" + srv.Listener.Addr().String()
	router := e.router()
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		router.ServeHTTP(sw, r)
		mu.Lock()
		log = append(log, r.Method+" "+r.URL.Path+" "+strconv.Itoa(sw.status))
		mu.Unlock()
	})
	srv.Start()
	t.Cleanup(srv.Close)
	return e.deps.BaseURL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), log...)
	}
}

// What the real client does with the endpoints around publish: it revalidates
// its cached index with If-None-Match and gets a 304, never sends HEAD, prints
// the registry's message for search and owner changes, and lists owners.
func TestRealCargo_ConditionalIndexSearchAndOwners(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base, requests := startRecordingServer(t, e)
		run := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test")
		work := t.TempDir()

		a := filepath.Join(work, "a")
		writeFiles(t, a, map[string]string{
			"Cargo.toml": "[package]\nname = \"kurra-real-a\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"a\"\nlicense = \"MIT\"\n",
			"src/lib.rs": "pub fn a() -> u32 { 1 }\n",
		})
		run.must(a, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")

		c := filepath.Join(work, "c")
		writeFiles(t, c, map[string]string{
			"Cargo.toml":  "[package]\nname = \"consumer\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\nkurra-real-a = { version = \"0.1\", registry = \"kurra\" }\n",
			"src/main.rs": "fn main() { println!(\"{}\", kurra_real_a::a()); }\n",
		})
		run.must(c, "fetch")
		run.must(c, "update")
		notModified := 0
		for _, r := range requests() {
			if strings.HasPrefix(r, "HEAD ") {
				t.Fatalf("cargo sent a HEAD request: %s", r)
			}
			if strings.HasPrefix(r, "GET /cargo/main/ku/rr/kurra-real-a ") && strings.HasSuffix(r, " 304") {
				notModified++
			}
		}
		if notModified == 0 {
			t.Fatalf("cargo's revalidation of the index was never answered 304:\n%s", strings.Join(requests(), "\n"))
		}

		out, err := run.cmd(a, "search", "kurra-real", "--registry", "kurra")
		if err == nil || !strings.Contains(out, "search is not supported") {
			t.Fatalf("cargo search: err = %v\n%s", err, out)
		}
		if out := run.must(a, "owner", "--list", "kurra-real-a", "--registry", "kurra"); strings.TrimSpace(out) == "" {
			t.Fatalf("cargo owner --list printed nothing")
		}
		out, err = run.cmd(a, "owner", "--add", "someone", "kurra-real-a", "--registry", "kurra")
		if err == nil || !strings.Contains(out, "managed in kurra") {
			t.Fatalf("cargo owner --add: err = %v\n%s", err, out)
		}
		out, err = newCargoRun(t, base+"/cargo/"+hostedSlug, tokenAdmin).cmd(a, "yank", "kurra-real-a@9.9.9", "--registry", "kurra")
		if err == nil || !strings.Contains(out, "no such published version") {
			t.Fatalf("cargo yank of an unknown version: err = %v\n%s", err, out)
		}
	})
}

// A registry the token cannot see is refused by the real client with the
// registry's own message.
func TestRealCargo_UnknownRegistryAndBadToken(t *testing.T) {
	e := newEnv(t)
	base := startServer(t, e)
	work := t.TempDir()
	writeFiles(t, work, map[string]string{
		"Cargo.toml": "[package]\nname = \"kurra-real-x\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"x\"\nlicense = \"MIT\"\n",
		"src/lib.rs": "",
	})

	run := newCargoRun(t, base+"/cargo/nope", "kurra_test")
	if out, err := run.cmd(work, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify"); err == nil {
		t.Fatalf("publish to an unknown registry succeeded:\n%s", out)
	}
	run = newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_bogus")
	if out, err := run.cmd(work, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify"); err == nil {
		t.Fatalf("publish with a bad token succeeded:\n%s", out)
	}
	if e.blobs.Len() != 0 {
		t.Fatal("a refused publish stored something")
	}
}
