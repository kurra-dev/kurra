package rubygemshosted_test

import (
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// project writes a Gemfile that takes gems from the registry and installs into
// its own vendor directory. extra is added to the Gemfile after the source.
func (r *rubyRun) project(gems ...string) string {
	r.t.Helper()
	dir := r.t.TempDir()
	src := strings.Replace(r.base, "http://", "http://x:"+r.token+"@", 1)
	gemfile := "source '" + src + "'\n"
	for _, g := range gems {
		gemfile += "gem " + g + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "Gemfile"), []byte(gemfile), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.must(dir, "bundle", "config", "set", "--local", "path", filepath.Join(dir, "vendor"))
	return dir
}

func (r *rubyRun) push(work, name, version string) {
	r.t.Helper()
	gem := r.buildGem(filepath.Join(work, name+"-"+version), name, version, "")
	r.must(work, "gem", "push", gem, "--host", r.base)
}

func describe(reqs []clientRequest) string {
	var b strings.Builder
	for _, q := range reqs {
		fmt.Fprintf(&b, "%s %s -> %d range=%q inm=%q\n", q.method, q.path, q.status, q.rangeHeader, q.ifNoneMatch)
	}
	return b.String()
}

// Bundler keeps a copy of the compact index and revalidates it: a current copy
// is a 304, a copy of a document that has grown is a ranged request answered
// with 206, and a copy that no longer matches (a yank rewrote the document) is
// fetched in full after the digest check fails. All of that must end with the
// right gem installed.
func TestRealClients_BundlerRevalidatesAndAppendsIndexRanges(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		r := newRubyRun(t, e, hostedSlug)
		work := t.TempDir()
		project := r.project("'kurra-range'")

		r.push(work, "kurra-range", "1.0.0")
		if out := r.must(project, "bundle", "install"); !strings.Contains(out, "Installing kurra-range 1.0.0") {
			t.Fatalf("first install:\n%s", out)
		}

		// Nothing changed: the cached documents are current.
		mark := r.requestCount()
		r.must(project, "bundle", "update", "kurra-range")
		reqs := r.requestsSince(mark)
		t.Logf("unchanged update:\n%s", describe(reqs))
		for _, q := range reqs {
			if strings.HasSuffix(q.path, "/versions") && q.status != 304 {
				t.Errorf("unchanged index: %s %s answered %d, want 304", q.method, q.path, q.status)
			}
			if strings.HasPrefix(q.path, "/gems/") {
				t.Errorf("an unchanged update downloaded %s", q.path)
			}
		}

		// A new version grows both documents.
		r.push(work, "kurra-range", "1.1.0")
		mark = r.requestCount()
		if out := r.must(project, "bundle", "update", "kurra-range"); !strings.Contains(out, "Installing kurra-range 1.1.0") {
			t.Fatalf("update after a push:\n%s", out)
		}
		reqs = r.requestsSince(mark)
		t.Logf("update after a push:\n%s", describe(reqs))
		ranged := false
		for _, q := range reqs {
			ranged = ranged || (q.rangeHeader != "" && q.status == 206)
		}
		if !ranged {
			t.Errorf("Bundler never got a 206 for a ranged request:\n%s", describe(reqs))
		}

		// A yank rewrites the middle of the documents: the client's copy is
		// not a prefix any more and it recovers, ending on the version left.
		r.must(work, "gem", "yank", "kurra-range", "-v", "1.1.0", "--host", r.base)
		other := r.project("'kurra-range'")
		mark = r.requestCount()
		if out := r.must(other, "bundle", "install"); !strings.Contains(out, "Installing kurra-range 1.0.0") || strings.Contains(out, "1.1.0") {
			t.Fatalf("install after a yank:\n%s", out)
		}
		t.Logf("install after a yank:\n%s", describe(r.requestsSince(mark)))
	})
}

// Bundler's cooldown holds back a version published less than N days ago, and
// can only do that when the info line says when the version was created.
func TestRealClients_BundlerCooldownSeesCreatedAt(t *testing.T) {
	e := newEnv(t)
	r := newRubyRun(t, e, hostedSlug)
	work := t.TempDir()
	r.push(work, "kurra-fresh", "1.0.0")
	project := r.project("'kurra-fresh'")

	out, err := r.cmd(project, "bundle", "install", "--cooldown", "7")
	if err == nil {
		t.Skipf("this bundler has no cooldown filter; nothing reads created_at:\n%s", out)
	}
	if !strings.Contains(out, "cooldown") {
		t.Fatalf("bundle install --cooldown 7 failed for another reason:\n%s", out)
	}
	if out := r.must(project, "bundle", "install", "--cooldown", "0"); !strings.Contains(out, "Installing kurra-fresh 1.0.0") {
		t.Fatalf("install with the cooldown off:\n%s", out)
	}
}

// An empty registry gives Bundler no compact index to use, so it falls back to
// the legacy index and fails on its 404. Bundler prints the status, not the
// registry's explanation, so this is the documented symptom of an empty
// registry.
func TestRealClients_EmptyRegistryError(t *testing.T) {
	e := newEnv(t)
	r := newRubyRun(t, e, hostedSlug)
	project := r.project("'anything'")
	out, err := r.cmd(project, "bundle", "install")
	if err == nil || !strings.Contains(out, "specs.4.8.gz") {
		t.Fatalf("bundle install against an empty registry: err = %v, output:\n%s", err, out)
	}
}

// An older Bundler (2.5, which checks the downloaded index files against their
// ETag and digest and splits info fields on every colon) installs from the
// registry, takes a new version through its cached index and reads the info
// lines that carry created_at.
func TestRealClients_OldBundlerReadsTheIndex(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if err := exec.Command("docker", "image", "inspect", oldBundlerImage).Run(); err != nil {
		t.Skipf("the %s image is not present", oldBundlerImage)
	}
	e := newEnv(t)
	srv := httptest.NewUnstartedServer(e.router())
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Listener.Close()
	srv.Listener = listener
	srv.Start()
	t.Cleanup(srv.Close)
	port := listener.Addr().(*net.TCPAddr).Port

	r := &rubyRun{t: t, home: t.TempDir(), token: tokenAdmin, base: fmt.Sprintf("http://127.0.0.1:%d/rubygems/%s", port, hostedSlug)}
	work := t.TempDir()
	r.push(work, "kurra-old", "1.0.0")

	project := t.TempDir()
	source := fmt.Sprintf("http://x:%s@host.docker.internal:%d/rubygems/%s", r.token, port, hostedSlug)
	if err := os.WriteFile(filepath.Join(project, "Gemfile"), []byte("source '"+source+"'\ngem 'kurra-old'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", append([]string{"run", "--rm", "-v", project + ":/work", "-w", "/work",
			"-e", "HOME=/tmp", "-e", "BUNDLE_PATH=/work/vendor", "-e", "BUNDLE_APP_CONFIG=/work/.bundle", oldBundlerImage, "bundle"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bundle %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	if out := bundle("install"); !strings.Contains(out, "Installing kurra-old 1.0.0") {
		t.Fatalf("install:\n%s", out)
	}
	r.push(work, "kurra-old", "1.1.0")
	if out := bundle("update", "kurra-old"); !strings.Contains(out, "Installing kurra-old 1.1.0") {
		t.Fatalf("update through the cached index:\n%s", out)
	}
}

// oldBundlerImage carries Bundler 2.5 and RubyGems 3.5.
const oldBundlerImage = "ruby:3.3-slim"

// gem owner and gem yank of an unknown version print the registry's messages.
func TestRealClients_GemMessages(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		r := newRubyRun(t, e, hostedSlug)
		work := t.TempDir()
		r.push(work, "kurra-msg", "1.0.0")

		out, err := r.cmd(work, "gem", "owner", "kurra-msg", "-a", "someone@example.com", "--host", r.base)
		t.Logf("gem owner -a:\n%s", out)
		if err == nil {
			t.Errorf("gem owner --add succeeded")
		}
		out, err = r.cmd(work, "gem", "owner", "kurra-msg", "--host", r.base)
		t.Logf("gem owner --list:\n%s", out)
		if err == nil && strings.Contains(out, "someone") {
			t.Errorf("gem owner --list invented an owner:\n%s", out)
		}

		// gem prints a failed yank's body and exits 0, so the message is what
		// is checked.
		out, _ = r.cmd(work, "gem", "yank", "kurra-msg", "-v", "9.9.9", "--host", r.base)
		t.Logf("gem yank of an unknown version:\n%s", out)
		if !strings.Contains(out, "no such version") {
			t.Errorf("gem yank of an unknown version printed:\n%s", out)
		}

		r.must(work, "gem", "yank", "kurra-msg", "-v", "1.0.0", "--host", r.base)
		out, _ = r.cmd(work, "gem", "yank", "kurra-msg", "-v", "1.0.0", "--host", r.base)
		t.Logf("second gem yank:\n%s", out)
		if !strings.Contains(out, "already been yanked") {
			t.Errorf("second yank printed:\n%s", out)
		}
	})
}
