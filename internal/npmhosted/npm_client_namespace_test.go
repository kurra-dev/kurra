package npmhosted_test

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// The real npm client against the namespace and trust rules: what `npm
// publish` prints when strict mode refuses a name (403) and when the guardrail
// refuses a public name (409), and that it publishes once a reservation or an
// override allows it.
func TestRealNpmClient_Namespace_FakeStore(t *testing.T) {
	realNpmNamespace(t, newNpmEnv(t))
}

// The same run against the real Postgres stores.
func TestRealNpmClient_Namespace_Postgres(t *testing.T) {
	realNpmNamespace(t, newPostgresNpmEnv(t))
}

func realNpmNamespace(t *testing.T, env *npmEnv) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipped with -short")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not installed")
	}

	var handler atomic.Pointer[http.Handler]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*handler.Load()).ServeHTTP(w, r) }))
	defer srv.Close()
	env.deps.BaseURL = srv.URL
	env.deps.NpmHosted.(*npmhosted.Handler).BaseURL = srv.URL
	var h http.Handler = api.NewRouter(env.deps)
	handler.Store(&h)

	root := t.TempDir()
	hostPort := strings.TrimPrefix(srv.URL, "http://")
	rc := filepath.Join(root, "npmrc")
	writeFile(t, rc, "registry="+srv.URL+"/npm/"+hostedSlug+"/\n//"+hostPort+"/npm/"+hostedSlug+"/:_authToken=kurra_test\n")
	client := &npmClient{t: t, home: filepath.Join(root, "home"), rc: rc}
	pkgDir := filepath.Join(root, "pkg")
	publish := func(name string) (string, error) {
		writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"`+name+`","version":"1.0.0","main":"index.js"}`)
		writeFile(t, filepath.Join(pkgDir, "index.js"), "module.exports = 1\n")
		return client.run(pkgDir, "publish", "--access", "public")
	}
	router := *handler.Load()
	regID := env.hostedRegID()

	// Strict mode: the 403 body is printed.
	env.setStrict(t, regID, true)
	out, err := publish("plain-pad")
	t.Logf("npm publish refused by strict mode:\n%s", out)
	if err == nil || !strings.Contains(out, "E403") || !strings.Contains(out, "no reservation") || !strings.Contains(out, "plain-pad") || !strings.Contains(out, "strict mode") {
		t.Fatalf("npm did not print the strict mode refusal (err %v):\n%s", err, out)
	}
	if everHostedHas(t, env, "plain-pad") {
		t.Fatal("a refused publish was recorded")
	}

	// A reservation of the scope admits it.
	mustReserve(t, env, router, regID, "@acme")
	if out, err := publish("@acme/widget"); err != nil {
		t.Fatalf("publish under a reserved scope: %v\n%s", err, out)
	}
	if !everHostedHas(t, env, "@acme/widget") {
		t.Fatal("the published name is not in the ever-hosted record")
	}

	// The guardrail: a public name is refused with 409. Strict mode is off so
	// only the guardrail is in play.
	env.setStrict(t, regID, false)
	env.upstream.setPublic("requests")
	out, err = publish("requests")
	t.Logf("npm publish refused by the guardrail:\n%s", out)
	if err == nil || !strings.Contains(out, "E409") || !strings.Contains(out, string(rbac.PermissionRegistriesAdmin)) || !strings.Contains(out, "requests") || !strings.Contains(out, mirrorSlug) {
		t.Fatalf("npm did not print the guardrail refusal (err %v):\n%s", err, out)
	}
	if everHostedHas(t, env, "requests") {
		t.Fatal("a refused publish was recorded")
	}

	// An administrator's override lets the same command through.
	if rec := env.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "npm", "name": "requests"}); rec.Code != http.StatusOK {
		t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
	}
	if out, err := publish("requests"); err != nil {
		t.Fatalf("publish after the override: %v\n%s", err, out)
	}

	// The tenant's mirror now refuses the published names for npm too.
	mirrorRC := filepath.Join(root, "mirror-npmrc")
	writeFile(t, mirrorRC, "registry="+srv.URL+"/npm/"+mirrorSlug+"/\n//"+hostPort+"/npm/"+mirrorSlug+"/:_authToken=kurra_test\n")
	mirror := &npmClient{t: t, home: filepath.Join(root, "home-mirror"), rc: mirrorRC}
	out, err = mirror.run(root, "view", "requests", "version")
	t.Logf("npm view of a hosted name through the mirror:\n%s", out)
	if err == nil || !strings.Contains(out, "E403") || !strings.Contains(out, "reserved") {
		t.Fatalf("the mirror served a hosted name (err %v):\n%s", err, out)
	}
}
