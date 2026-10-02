package rubygemshosted_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real gem and bundler clients against an administrator's removal and
// against `gem yank`: a project pinned by its lockfile cannot install the
// version once it is removed, a restore makes it install again, and a purge
// ends it for good.
func TestRealClients_RemoveRestorePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		r := newRubyRun(t, e, hostedSlug)
		work := t.TempDir()
		gem := r.buildGem(filepath.Join(work, "g"), "kurra-removal", "1.0.0", "")
		r.must(work, "gem", "push", gem, "--host", r.base)

		// The first project resolves and locks the version.
		src := strings.Replace(r.base, "http://", "http://x:"+r.token+"@", 1)
		gemfile := "source '" + src + "'\ngem 'kurra-removal', '1.0.0'\n"
		first := t.TempDir()
		if err := os.WriteFile(filepath.Join(first, "Gemfile"), []byte(gemfile), 0o644); err != nil {
			t.Fatal(err)
		}
		r.must(first, "bundle", "config", "set", "--local", "path", filepath.Join(first, "vendor"))
		if out := r.must(first, "bundle", "install"); !strings.Contains(out, "Installing kurra-removal 1.0.0") {
			t.Fatalf("first install:\n%s", out)
		}
		lock, err := os.ReadFile(filepath.Join(first, "Gemfile.lock"))
		if err != nil {
			t.Fatal(err)
		}

		// installLocked installs from the lockfile into a clean project.
		installLocked := func() (string, error) {
			dir := t.TempDir()
			for name, body := range map[string][]byte{"Gemfile": []byte(gemfile), "Gemfile.lock": lock} {
				if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r.must(dir, "bundle", "config", "set", "--local", "path", filepath.Join(dir, "vendor"))
			return r.cmd(dir, "bundle", "install")
		}
		if out, err := installLocked(); err != nil {
			t.Fatalf("locked install before the removal: %v\n%s", err, out)
		}

		remove := e.gemURL("kurra-removal", "1.0.0")
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, remove, tokenAdmin)
		if out, err := installLocked(); err == nil {
			t.Fatalf("a locked install of a removed version succeeded:\n%s", out)
		}
		// The removed number is never reused.
		out, err := r.cmd(work, "gem", "push", gem, "--host", r.base)
		if err == nil || !strings.Contains(out, "removed") {
			t.Fatalf("a repush of a removed version: err = %v\n%s", err, out)
		}

		// Restore: the pin installs again.
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("kurra-removal", "1.0.0", "restore"), tokenAdmin)
		if out, err := installLocked(); err != nil {
			t.Fatalf("locked install after the restore: %v\n%s", err, out)
		}

		// gem yank is the same removal, and a restore undoes it too.
		r.must(work, "gem", "yank", "kurra-removal", "-v", "1.0.0", "--host", r.base)
		if out, err := installLocked(); err == nil {
			t.Fatalf("a locked install of a yanked version succeeded:\n%s", out)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("kurra-removal", "1.0.0", "restore"), tokenAdmin)
		if out, err := installLocked(); err != nil {
			t.Fatalf("locked install after restoring a yank: %v\n%s", err, out)
		}

		// Purge ends it: removed, purged, and no restore.
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, remove, tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("kurra-removal", "1.0.0", "purge"), tokenAdmin)
		if out, err := installLocked(); err == nil {
			t.Fatalf("a locked install of a purged version succeeded:\n%s", out)
		}
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.gemURL("kurra-removal", "1.0.0", "restore"), tokenAdmin)
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("%d requests reached the mirror's upstream", e.upstreamHits.Load())
		}
	})
}
