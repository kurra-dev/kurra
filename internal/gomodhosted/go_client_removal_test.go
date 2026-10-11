package gomodhosted_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real go command against an administrator's removal: a project pinned by
// its go.mod and go.sum cannot download the version from a clean module cache
// once it is removed, a restore makes it build again, and a purge ends it for
// good. A warm module cache keeps building throughout, as the cache is the
// client's own.
func TestGoClient_RemoveRestorePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base, host, cert := tlsServer(t, e.router())
		router := e.router()

		const mod = "example.com/acme/foo"
		for _, v := range []string{"v1.0.0", "v1.1.0"} {
			e.mustUpload(t, router, mod, v, buildModuleZipWith(t, mod, v, "1.21", fooSource))
		}
		proxy := base + "/go/" + hostedSlug

		// The first project resolves and pins v1.0.0.
		warm := newGoRun(t, proxy, host, cert, "kurra_test")
		first := newConsumer(t, mod)
		warm.must(first, "get", mod+"@v1.0.0")
		warm.must(first, "build", "./...")
		goMod, err := os.ReadFile(filepath.Join(first, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		goSum, err := os.ReadFile(filepath.Join(first, "go.sum"))
		if err != nil {
			t.Fatal(err)
		}
		main, err := os.ReadFile(filepath.Join(first, "main.go"))
		if err != nil {
			t.Fatal(err)
		}

		// build runs the pinned project in a clean module cache.
		build := func() (string, error) {
			dir := t.TempDir()
			for name, body := range map[string][]byte{"go.mod": goMod, "go.sum": goSum, "main.go": main} {
				if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return newGoRun(t, proxy, host, cert, "kurra_test").cmd(dir, "build", "./...")
		}
		if out, err := build(); err != nil {
			t.Fatalf("clean build before the removal: %v\n%s", err, out)
		}

		one := adminBody{"module": mod, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		out, err := build()
		if err == nil || !strings.Contains(out, "404") {
			t.Fatalf("a clean build of a removed version: err = %v\n%s", err, out)
		}
		// The version is gone from the list too, and the other one is not.
		if got := warm.must(first, "list", "-m", "-versions", mod); strings.TrimSpace(got) != mod+" v1.1.0" {
			t.Fatalf("go list -m -versions after the removal = %q", got)
		}
		// The client's own warm cache is unaffected.
		warm.must(first, "build", "./...")
		// A removed version is never uploaded again.
		if code := e.upload(t, router, e.hosted, mod, "v1.0.0", buildModuleZipWith(t, mod, "v1.0.0", "1.21", "package foo // again\n")).Code; code != http.StatusConflict {
			t.Fatalf("re-upload of a removed version: status = %d, want 409", code)
		}

		// Restore: the pin downloads again, with the bytes go.sum has.
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		if out, err := build(); err != nil {
			t.Fatalf("clean build after the restore: %v\n%s", err, out)
		}

		// Purge ends it: removed, purged, and no restore.
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, one)
		out, err = build()
		if err == nil || !strings.Contains(out, "404") {
			t.Fatalf("a clean build of a purged version: err = %v\n%s", err, out)
		}
		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, one)
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", e.upstreamHits.Load())
		}
	})
}
