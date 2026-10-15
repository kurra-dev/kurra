package npmhosted_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// The real npm client against the write side of a hosted registry, with a
// token that may only publish, one that may only unpublish and an
// administrator: what each command does, and what the client prints when the
// registry refuses.
func TestRealNpmClient_Writes_FakeStore(t *testing.T) {
	realNpmWrites(t, newNpmEnv(t))
}

// The same run against the real Postgres store.
func TestRealNpmClient_Writes_Postgres(t *testing.T) {
	realNpmWrites(t, newPostgresNpmEnv(t))
}

func realNpmWrites(t *testing.T, env *npmEnv) {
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
	registry := srv.URL + "/npm/" + hostedSlug + "/"
	clientFor := func(name, token string) *npmClient {
		rc := filepath.Join(root, name+".npmrc")
		writeFile(t, rc, "registry="+registry+"\n//"+hostPort+"/npm/"+hostedSlug+"/:_authToken="+token+"\n")
		return &npmClient{t: t, home: filepath.Join(root, "home-"+name), rc: rc}
	}
	publisher := clientFor("publisher", "kurra_test")
	unpublisher := clientFor("unpublisher", tokenUnpublish)
	admin := clientFor("admin", tokenAdmin)

	pkgDir := filepath.Join(root, "pkg")
	publish := func(name, version string) {
		t.Helper()
		writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"`+name+`","version":"`+version+`","main":"index.js"}`)
		writeFile(t, filepath.Join(pkgDir, "index.js"), "module.exports = '"+version+"'\n")
		publisher.mustRun(pkgDir, "publish", "--access", "public")
	}
	versions := func(name string) string {
		t.Helper()
		out, err := admin.run(root, "view", name, "versions", "--json")
		if err != nil {
			return "[]"
		}
		return strings.Join(strings.Fields(out), "")
	}

	for _, name := range []string{"@acme/widget", "plain-widget"} {
		t.Run(name, func(t *testing.T) {
			publish(name, "1.0.0")
			publish(name, "1.1.0")
			publish(name, "1.2.0")

			// dist-tag and deprecate with the publish-only token.
			publisher.mustRun(root, "dist-tag", "add", name+"@1.0.0", "stable")
			if out := publisher.mustRun(root, "dist-tag", "ls", name); !strings.Contains(out, "stable: 1.0.0") {
				t.Fatalf("dist-tag ls = %q", out)
			}
			publisher.mustRun(root, "deprecate", name+"@1.0.0", "use a newer one")
			if out := publisher.mustRun(root, "view", name+"@1.0.0", "deprecated"); !strings.Contains(out, "use a newer one") {
				t.Fatalf("deprecated = %q", out)
			}
			publisher.mustRun(root, "deprecate", name+"@1.0.0", "")
			publisher.mustRun(root, "dist-tag", "rm", name, "stable")

			// owner add: refused with the registry's message, nothing removed.
			out, err := admin.run(root, "owner", "add", "alice", name)
			if err == nil {
				t.Fatalf("npm owner add succeeded:\n%s", out)
			}
			t.Logf("npm owner add:\n%s", out)
			if !strings.Contains(out, "not supported") {
				t.Fatalf("npm owner add did not print the registry's message:\n%s", out)
			}
			if got := versions(name); got != `["1.0.0","1.1.0","1.2.0"]` {
				t.Fatalf("versions after owner add = %s", got)
			}

			// A publish-only token cannot unpublish: npm shows the 403 body
			// and nothing is removed, for one version and for the package.
			for _, args := range [][]string{{"unpublish", name + "@1.2.0", "--force"}, {"unpublish", name, "--force"}} {
				out, err := publisher.run(root, args...)
				if err == nil || !strings.Contains(out, "E403") || !strings.Contains(out, string(rbac.PermissionNPMDelete)) {
					t.Fatalf("npm %v with a publish-only token: err=%v\n%s", args, err, out)
				}
				if got := versions(name); got != `["1.0.0","1.1.0","1.2.0"]` {
					t.Fatalf("versions after the refused npm %v = %s", args, got)
				}
			}

			// An unpublish token removes one version, and the install of a
			// removed version fails.
			unpublisher.mustRun(root, "unpublish", name+"@1.2.0", "--force")
			if got := versions(name); got != `["1.0.0","1.1.0"]` {
				t.Fatalf("versions after unpublishing 1.2.0 = %s", got)
			}
			if out := admin.mustRun(root, "dist-tag", "ls", name); !strings.Contains(out, "latest: 1.1.0") {
				t.Fatalf("latest was not repointed: %q", out)
			}
			app := filepath.Join(root, "app-"+strings.ReplaceAll(name, "/", "-"))
			writeFile(t, filepath.Join(app, "package.json"), `{"name":"app","version":"1.0.0","dependencies":{"`+name+`":"1.2.0"}}`)
			if out, err := admin.run(app, "install"); err == nil {
				t.Fatalf("install of an unpublished version succeeded:\n%s", out)
			}

			// ...and the whole package, after which a new version is accepted at once.
			unpublisher.mustRun(root, "unpublish", name, "--force")
			if got := versions(name); got != "[]" {
				t.Fatalf("versions after the whole unpublish = %s", got)
			}
			publish(name, "2.0.0")
			if got := versions(name); got != `["2.0.0"]` {
				t.Fatalf("versions after republishing = %s", got)
			}
		})
	}

	// Writes were audited.
	var published, removed, refused int
	for _, e := range env.audits.all() {
		switch e.Action {
		case "hosted.publish":
			published++
		case "hosted.delete":
			removed++
		case "hosted.refused":
			refused++
		}
	}
	if published < 8 || removed < 4 || refused < 6 {
		t.Fatalf("audit events: %d publishes, %d removals, %d refusals; expected at least 8, 4 and 6", published, removed, refused)
	}
}

// The real npm client against removal: after `npm unpublish` a lockfile that
// pins the version fails to install with a 404, an administrator's restore
// makes the same lockfile install again, and a purge ends it for good (the
// version can be neither restored nor published again).
func TestRealNpmClient_Removal_FakeStore(t *testing.T) {
	realNpmRemoval(t, newNpmEnv(t))
}

func TestRealNpmClient_Removal_Postgres(t *testing.T) {
	realNpmRemoval(t, newPostgresNpmEnv(t))
}

func realNpmRemoval(t *testing.T, env *npmEnv) {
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
	router := api.NewRouter(env.deps)
	var h http.Handler = router
	handler.Store(&h)

	root := t.TempDir()
	hostPort := strings.TrimPrefix(srv.URL, "http://")
	rc := filepath.Join(root, "npmrc")
	writeFile(t, rc, "registry="+srv.URL+"/npm/"+hostedSlug+"/\n//"+hostPort+"/npm/"+hostedSlug+"/:_authToken="+tokenAdmin+"\n")
	client := &npmClient{t: t, home: filepath.Join(root, "home"), rc: rc}

	pkgDir := filepath.Join(root, "pkg")
	publish := func(version string) (string, error) {
		writeFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"@acme/widget","version":"`+version+`","main":"index.js"}`)
		writeFile(t, filepath.Join(pkgDir, "index.js"), "module.exports = '"+version+"'\n")
		return client.run(pkgDir, "publish", "--access", "public")
	}
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if out, err := publish(v); err != nil {
			t.Fatalf("publish %s: %v\n%s", v, err, out)
		}
	}

	// A project whose lockfile pins 1.1.0.
	app := filepath.Join(root, "app")
	writeFile(t, filepath.Join(app, "package.json"), `{"name":"app","version":"1.0.0","dependencies":{"@acme/widget":"1.1.0"}}`)
	client.mustRun(app, "install")
	// Every install runs with an empty npm cache, like a CI machine: a warm
	// cache would serve the tarball by its lockfile integrity without asking
	// the registry at all.
	installs := 0
	install := func() (string, error) {
		if err := os.RemoveAll(filepath.Join(app, "node_modules")); err != nil {
			t.Fatal(err)
		}
		installs++
		ci := &npmClient{t: t, home: filepath.Join(root, "ci-home-"+strconv.Itoa(installs)), rc: rc}
		return ci.run(app, "ci")
	}
	if out, err := install(); err != nil {
		t.Fatalf("npm ci before the unpublish: %v\n%s", err, out)
	}

	// npm unpublish reports success; the pinned install now fails with a 404.
	out := client.mustRun(root, "unpublish", "@acme/widget@1.1.0", "--force")
	if !strings.Contains(out, "@acme/widget@1.1.0") {
		t.Fatalf("npm unpublish output = %q", out)
	}
	if out, err := install(); err == nil || !strings.Contains(out, "404") {
		t.Fatalf("npm ci of an unpublished pinned version: err=%v\n%s", err, out)
	}
	if out := client.mustRun(root, "view", "@acme/widget", "dist-tags.latest"); !strings.Contains(out, "1.0.0") {
		t.Fatalf("latest after the unpublish = %q", out)
	}
	// The same version cannot be published again.
	if out, err := publish("1.1.0"); err == nil || !strings.Contains(out, "removed") {
		t.Fatalf("npm publish of a removed version: err=%v\n%s", err, out)
	}

	// An administrator restores it: the same lockfile installs again.
	mustAdmin(t, env.admin(router, tokenAdmin, "restore", map[string]string{"name": "@acme/widget", "version": "1.1.0"}), "ready")
	if out, err := install(); err != nil {
		t.Fatalf("npm ci after the restore: %v\n%s", err, out)
	}
	if out := client.mustRun(root, "view", "@acme/widget", "dist-tags.latest"); !strings.Contains(out, "1.1.0") {
		t.Fatalf("latest after the restore = %q", out)
	}

	// Remove and purge: gone for good.
	client.mustRun(root, "unpublish", "@acme/widget@1.1.0", "--force")
	mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "@acme/widget", "version": "1.1.0"}), "purged")
	if out, err := install(); err == nil || !strings.Contains(out, "404") {
		t.Fatalf("npm ci of a purged version: err=%v\n%s", err, out)
	}
	if rec := env.admin(router, tokenAdmin, "restore", map[string]string{"name": "@acme/widget", "version": "1.1.0"}); rec.Code != http.StatusConflict {
		t.Fatalf("restore of a purged version: status = %d", rec.Code)
	}
	if out, err := publish("1.1.0"); err == nil {
		t.Fatalf("npm publish of a purged version succeeded:\n%s", out)
	}
}
