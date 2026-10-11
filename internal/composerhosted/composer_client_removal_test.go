package composerhosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// The real composer against an administrator's removal: a project pinned by its
// composer.lock cannot download the removed version from a cold cache, a
// restore makes it install again, and a purge ends it for good. A name whose
// versions were all removed does not fall through to a package of the same
// name in a repository after it.
func TestRealComposer_RemoveRestorePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)
		install := func(lock string, repos ...any) composerRun {
			if len(repos) == 0 {
				repos = []any{client.hostedRepo(hostedSlug), map[string]any{"packagist.org": false}}
			}
			return client.runProject(project{
				repositories: repos, require: map[string]string{widgets: "1.0.0"},
				auth: client.basicAuth("kurra_test"), lock: lock, script: installCmd,
			})
		}
		for _, v := range []string{"1.0.0", "1.1.0"} {
			e.mustUpload(t, router, v, buildZip(t, zipSpec{name: widgets, payload: v}))
		}

		// The first project resolves and pins 1.0.0.
		res := install("")
		if res.err != nil || res.lockedPackage(widgets)["version"] != "1.0.0" {
			t.Fatalf("first install: err = %v\n%s", res.err, res.output)
		}
		lock := res.lockText
		if res = install(lock); res.err != nil {
			t.Fatalf("install from the lock before the removal: %v\n%s", res.err, res.output)
		}

		one := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		res = install(lock)
		if res.err == nil || !strings.Contains(res.output, "404") {
			t.Fatalf("a cold-cache install of a removed version: err = %v\n%s; want a 404 failure", res.err, res.output)
		}
		// Resolving the removed version afresh finds nothing, and the other
		// version is untouched.
		if res = install(""); res.err == nil {
			t.Fatalf("resolving a removed version succeeded:\n%s", res.output)
		}
		res = client.run(hostedSlug, "kurra_test", "stable", map[string]string{widgets: "^1.0"})
		if res.err != nil || res.lockedPackage(widgets)["version"] != "1.1.0" {
			t.Fatalf("install of what remains: err = %v\n%s; want 1.1.0", res.err, res.output)
		}

		// Restore: the pin downloads again, with the bytes its lock has.
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		if res = install(lock); res.err != nil {
			t.Fatalf("install from the lock after the restore: %v\n%s", res.err, res.output)
		}

		// Purge ends it: removed, purged, and no restore.
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, one)
		res = install(lock)
		if res.err == nil || !strings.Contains(res.output, "404") {
			t.Fatalf("a cold-cache install of a purged version: err = %v\n%s; want a 404 failure", res.err, res.output)
		}
		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, one)

		// Every version removed: the name stays with the registry, so Composer
		// does not use the package of the same name in the next repository.
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		res = client.runProject(project{
			repositories: []any{client.hostedRepo(hostedSlug), publicLookalike(), map[string]any{"packagist.org": false}},
			require:      map[string]string{widgets: "*"}, auth: client.basicAuth("kurra_test"),
			script: "composer update --no-interaction --no-progress --no-install --no-scripts --no-plugins 2>&1",
		})
		if res.err == nil || res.lockedPackage(widgets) != nil || strings.Contains(res.output, "9.9.9") {
			t.Fatalf("all versions removed: err = %v\n%s; want a failure and no fall-through to 9.9.9", res.err, res.output)
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", e.upstreamHits.Load())
		}
	})
}
