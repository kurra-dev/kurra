package cargohosted_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The real cargo client against an administrator's removal: a build that
// already holds the crate keeps working, but a clean build of the pinned
// version fails with the registry's message, `cargo update` stops selecting
// the version, a restore makes it install again, and a purge ends it for good.
func TestRealCargo_RemoveRestorePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base := startServer(t, e)
		run := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test")
		work := t.TempDir()

		lib := filepath.Join(work, "lib")
		writeFiles(t, lib, map[string]string{
			"Cargo.toml": "[package]\nname = \"kurra-removal-lib\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"lib\"\nlicense = \"MIT\"\n",
			"src/lib.rs": "pub fn n() -> u32 { 7 }\n",
		})
		run.must(lib, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")

		app := filepath.Join(work, "app")
		writeFiles(t, app, map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" +
				"[dependencies]\nkurra-removal-lib = { version = \"=0.1.0\", registry = \"kurra\" }\n",
			"src/main.rs": "fn main() { println!(\"{}\", kurra_removal_lib::n()); }\n",
		})
		if out := run.must(app, "run", "--quiet"); strings.TrimSpace(out) != "7" {
			t.Fatalf("app printed %q, want 7", out)
		}

		// A build that already holds the crate does not ask the registry.
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("kurra-removal-lib", "0.1.0"), tokenAdmin)
		run.must(app, "build", "--locked")

		// A clean build of the pinned version fails with the registry's message.
		cold := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test")
		out, err := cold.cmd(app, "fetch", "--locked")
		if err == nil {
			t.Fatalf("a clean fetch of a removed version succeeded:\n%s", out)
		}
		if !strings.Contains(out, "removed by an administrator") {
			t.Fatalf("cargo did not show why the download failed:\n%s", out)
		}
		// The removed version is yanked in the index, so a new resolution
		// does not pick it.
		fresh := filepath.Join(work, "fresh")
		writeFiles(t, fresh, map[string]string{
			"Cargo.toml": "[package]\nname = \"fresh\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" +
				"[dependencies]\nkurra-removal-lib = { version = \"0.1\", registry = \"kurra\" }\n",
			"src/main.rs": "fn main() {}\n",
		})
		if out, err := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test").cmd(fresh, "generate-lockfile"); err == nil {
			t.Fatalf("a new resolution selected a removed version:\n%s", out)
		}

		// Restore: the pin installs again from a clean cache.
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("kurra-removal-lib", "0.1.0", "restore"), tokenAdmin)
		newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test").must(app, "fetch", "--locked")

		// Purge ends it: removed, purged, and no restore.
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("kurra-removal-lib", "0.1.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("kurra-removal-lib", "0.1.0", "purge"), tokenAdmin)
		if out, err := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test").cmd(app, "fetch", "--locked"); err == nil {
			t.Fatalf("a clean fetch of a purged version succeeded:\n%s", out)
		}
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.crateURL("kurra-removal-lib", "0.1.0", "restore"), tokenAdmin)

		// The removed number is never reused: cargo sees the version in the
		// index and refuses to publish it again before sending anything.
		out, err = run.cmd(lib, "publish", "--registry", "kurra", "--allow-dirty", "--no-verify")
		if err == nil || !strings.Contains(out, "already exists") {
			t.Fatalf("republish of a purged version: err = %v\n%s", err, out)
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", e.upstreamHits.Load())
		}
	})
}
