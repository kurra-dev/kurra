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
	publisher := clientFor("publisher", "cg_test")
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
				if err == nil || !strings.Contains(out, "E403") || !strings.Contains(out, "npm:unpublish") {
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
