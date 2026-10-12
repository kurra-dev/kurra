package npmhosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
)

// The real npm client against the metadata a hosted registry serves: the
// per-version publish times that --before reads, the endpoints behind
// whoami, ping and provenance publishing, and the abbreviated install
// document.
func TestRealNpmClient_Metadata_FakeStore(t *testing.T) { realNpmMetadata(t, newNpmEnv(t)) }

func TestRealNpmClient_Metadata_Postgres(t *testing.T) { realNpmMetadata(t, newPostgresNpmEnv(t)) }

func realNpmMetadata(t *testing.T, env *npmEnv) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipped with -short")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not installed")
	}

	var (
		handler atomic.Pointer[http.Handler]
		mu      sync.Mutex
		paths   []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		(*handler.Load()).ServeHTTP(w, r)
	}))
	defer srv.Close()
	env.deps.BaseURL = srv.URL
	env.deps.NpmHosted.(*npmhosted.Handler).BaseURL = srv.URL
	var h http.Handler = api.NewRouter(env.deps)
	handler.Store(&h)

	root := t.TempDir()
	hostPort := strings.TrimPrefix(srv.URL, "http://")
	rc := filepath.Join(root, "npmrc")
	writeFile(t, rc, "registry="+srv.URL+"/npm/"+hostedSlug+"/\n//"+hostPort+"/npm/"+hostedSlug+"/:_authToken="+tokenAdmin+"\n")
	client := &npmClient{t: t, home: filepath.Join(root, "home"), rc: rc}

	pkgDir := filepath.Join(root, "pkg")
	publish := func(version string, args ...string) {
		t.Helper()
		writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"@acme/timed","version":"`+version+`","description":"a timed package","main":"index.js"}`)
		writeFile(t, filepath.Join(pkgDir, "index.js"), "module.exports = '"+version+"'\n")
		client.mustRun(pkgDir, append([]string{"publish", "--access", "public"}, args...)...)
	}
	installed := func(app string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(app, "node_modules", "@acme", "timed", "package.json"))
		if err != nil {
			t.Fatalf("read installed package: %v", err)
		}
		var manifest struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(b, &manifest); err != nil {
			t.Fatalf("installed package.json: %v\n%s", err, b)
		}
		return manifest.Version
	}

	publish("1.0.0")
	time.Sleep(1100 * time.Millisecond)
	cutoff := time.Now().UTC().Format(time.RFC3339)
	time.Sleep(1100 * time.Millisecond)
	publish("1.1.0")

	// npm view reads the packument and its time map.
	if out := client.mustRun(root, "view", "@acme/timed", "time", "--json"); !strings.Contains(out, `"1.0.0"`) || !strings.Contains(out, `"1.1.0"`) || !strings.Contains(out, `"created"`) {
		t.Fatalf("npm view time:\n%s", out)
	}
	if out := strings.TrimSpace(client.mustRun(root, "view", "@acme/timed", "description")); out != "a timed package" {
		t.Fatalf("npm view description = %q", out)
	}
	if out := strings.TrimSpace(client.mustRun(root, "view", "@acme/timed@1.0.0", "dist.integrity")); !strings.HasPrefix(out, "sha512-") {
		t.Fatalf("npm view dist.integrity = %q", out)
	}

	// --before: the install picks the newest version published by the cutoff.
	app := filepath.Join(root, "app")
	writeFile(t, filepath.Join(app, "package.json"), `{"name":"app","version":"1.0.0","dependencies":{"@acme/timed":"^1.0.0"}}`)
	client.mustRun(app, "install", "--before", cutoff)
	if got := installed(app); got != "1.0.0" {
		t.Fatalf("install --before %s picked %s, want 1.0.0", cutoff, got)
	}
	latest := filepath.Join(root, "app-latest")
	writeFile(t, filepath.Join(latest, "package.json"), `{"name":"app","version":"1.0.0","dependencies":{"@acme/timed":"^1.0.0"}}`)
	client.mustRun(latest, "install")
	if got := installed(latest); got != "1.1.0" {
		t.Fatalf("plain install picked %s, want 1.1.0", got)
	}

	// whoami and ping.
	if out := strings.TrimSpace(client.mustRun(root, "whoami")); out != "user:user-admin" {
		t.Fatalf("npm whoami = %q", out)
	}
	if out := client.mustRun(root, "ping"); !strings.Contains(out, "PONG") {
		t.Fatalf("npm ping:\n%s", out)
	}

	// Provenance without --access public: the client asks the registry for
	// the package's visibility and carries on until the build environment
	// (no OIDC token here) stops it. It must not stop at the visibility check.
	provenance := &npmClient{t: t, home: filepath.Join(root, "home-prov"), rc: rc, env: []string{
		"GITHUB_ACTIONS=true", "ACTIONS_ID_TOKEN_REQUEST_URL=" + srv.URL + "/oidc-token", "ACTIONS_ID_TOKEN_REQUEST_TOKEN=x",
	}}
	writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"@acme/prov","version":"1.0.0","main":"index.js"}`)
	out, err := provenance.run(pkgDir, "publish", "--provenance")
	if err == nil {
		t.Fatalf("a provenance publish without an OIDC token succeeded:\n%s", out)
	}
	t.Logf("npm publish --provenance:\n%s", out)
	if strings.Contains(out, "Can't generate provenance for new or private package") {
		t.Fatalf("the visibility check refused the publish:\n%s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	seen := false
	for _, p := range paths {
		// Newer npm sends a doubled slash after the registry's trailing one.
		seen = seen || strings.ReplaceAll(p, "//", "/") == "GET /npm/"+hostedSlug+"/-/package/@acme/prov/visibility"
	}
	if !seen {
		t.Fatalf("the client never asked for the package's visibility; requests: %v", paths)
	}
}
