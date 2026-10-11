package api

import (
	"context"
	"crypto/md5" //nolint:gosec // the compact index names info files by MD5
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// switchableAge is an AgeChecker whose listing rule can be turned on and off
// while a client is running, like a policy being enabled or a version ageing in.
type switchableAge struct {
	on   atomic.Bool
	rule ageTestRule
}

func (*switchableAge) CheckAge(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeVerdict, error) {
	return cache.AgeVerdict{}, nil
}

func (s *switchableAge) AgeRule(context.Context, auth.Principal, registry.Artifact, cache.ReleaseTimer) (cache.AgeRule, error) {
	if !s.on.Load() {
		return nil, nil
	}
	return s.rule, nil
}

// A real bundler against kurra's RubyGems mirror with a filtered info file.
// kurra serves the upstream's `versions` file untouched, so its per-gem MD5
// no longer describes a filtered info file; this is the case where bundler
// could error or loop. Opt in with KURRA_BUNDLER_SMOKE=1 (needs ruby, gem and
// bundler on PATH).
func TestRubyGemsAge_RealBundlerAgainstFilteredInfo(t *testing.T) {
	if os.Getenv("KURRA_BUNDLER_SMOKE") == "" {
		t.Skip("set KURRA_BUNDLER_SMOKE=1 to run the real-bundler smoke test")
	}
	for _, tool := range []string{"ruby", "gem", "bundle"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	work := t.TempDir()

	// Three real gem files; the upstream publishes them one by one. 1.0.0
	// predates the cutoff, 2.0.0 and 3.0.0 are newer than it.
	type smokeGem struct {
		version, created string
		file             []byte
	}
	all := []smokeGem{
		{version: "1.0.0", created: "2026-01-01T00:00:00Z"},
		{version: "2.0.0", created: "2026-10-05T00:00:00Z"},
		{version: "3.0.0", created: "2026-10-06T00:00:00Z"},
	}
	for i := range all {
		all[i].file = buildSmokeGem(t, filepath.Join(work, "build-"+all[i].version), all[i].version)
	}

	// An upstream serving a compact index for gem "agegem"; `published` is how
	// many of the gems it has released so far.
	var published atomic.Int32
	published.Store(2)
	render := func() (info, versions string) {
		n := int(published.Load())
		info = "---\n"
		var list []string
		for _, g := range all[:n] {
			info += fmt.Sprintf("%s |checksum:%s,created_at:%s\n", g.version, sha256Hex(string(g.file)), g.created)
			list = append(list, g.version)
		}
		versions = "created_at: 2026-01-01T00:00:00Z\n---\n" + fmt.Sprintf("agegem %s %s\n", strings.Join(list, ","), md5Hex(info))
		return info, versions
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, versions := render()
		switch {
		case r.URL.Path == "/versions":
			serveSmoke(w, r, versions)
		case r.URL.Path == "/names":
			serveSmoke(w, r, "---\nagegem\n")
		case r.URL.Path == "/info/agegem":
			serveSmoke(w, r, info)
		case strings.HasPrefix(r.URL.Path, "/gems/agegem-"):
			v := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/gems/agegem-"), ".gem")
			for _, g := range all[:published.Load()] {
				if g.version == v {
					_, _ = w.Write(g.file)
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()

	env := newRubyGemsMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "smoke", DisplayName: "smoke", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	age := &switchableAge{rule: ageTestRule{cutoff: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}}
	env.deps.Gateway.Age = age
	router := NewRouter(env.deps)
	kurra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "kurra_test")
		router.ServeHTTP(w, r)
	}))
	defer kurra.Close()

	proj := filepath.Join(work, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	gemfile := fmt.Sprintf("source %q\ngem \"agegem\"\n", kurra.URL+"/rubygems/smoke/")
	if err := os.WriteFile(filepath.Join(proj, "Gemfile"), []byte(gemfile), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("bundle", args...)
		cmd.Dir = proj
		cmd.Env = append(os.Environ(),
			"HOME="+work,
			"BUNDLE_USER_HOME="+filepath.Join(work, "bundlehome"),
			"BUNDLE_APP_CONFIG="+filepath.Join(proj, ".bundle"),
			"BUNDLE_PATH="+filepath.Join(work, "vendor"),
			"BUNDLE_DISABLE_VERSION_CHECK=true",
			"BUNDLE_SILENCE_ROOT_WARNING=true",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bundle %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	locked := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(proj, "Gemfile.lock"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, "agegem (") {
				return strings.TrimSpace(line)
			}
		}
		t.Fatalf("agegem not in the lockfile:\n%s", b)
		return ""
	}

	age.on.Store(true)
	bundle("install")
	if got := locked(); got != "agegem (1.0.0)" {
		t.Fatalf("with the policy on bundler chose %q, want 1.0.0", got)
	}
	bundle("update") // warm local cache against a filtered info file
	if got := locked(); got != "agegem (1.0.0)" {
		t.Fatalf("second resolve chose %q, want 1.0.0", got)
	}

	age.on.Store(false) // the policy is removed, or 2.0.0 aged in
	bundle("update")
	if got := locked(); got != "agegem (2.0.0)" {
		t.Fatalf("with no policy bundler chose %q, want 2.0.0", got)
	}

	// A new version is published while bundler holds the full info file and
	// the policy is back on. The upstream's `versions` entry changes, so
	// bundler asks for the tail of the info file (kurra answers 416: the
	// filtered body is shorter than bundler's cached copy), falls back to a
	// full fetch, and sees the filtered file. It must neither fail nor pick
	// the new version. It may keep 2.0.0 because that gem is already
	// installed locally; bundler resolves over installed gems too. (Without a
	// new upstream release bundler trusts its cached full file, whose MD5
	// still matches `versions`: kurra does not rewrite `versions`, and the
	// download gate refuses any too-new .gem.)
	published.Store(3)
	age.on.Store(true)
	bundle("update")
	if got := locked(); got == "agegem (3.0.0)" {
		t.Fatal("bundler picked the new too-new release through the filter")
	}
}

// serveSmoke serves body with the ETag and Range handling of a compact index.
func serveSmoke(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("ETag", `"`+md5Hex(body)+`"`)
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s)) //nolint:gosec // see the import
	return hex.EncodeToString(sum[:])
}

// buildSmokeGem builds a tiny gem with `gem build` and returns its bytes.
func buildSmokeGem(t *testing.T, dir, version string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "agegem.rb"), []byte("module Agegem; end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := fmt.Sprintf("Gem::Specification.new do |s|\n  s.name = 'agegem'\n  s.version = %q\n  s.summary = 'age smoke'\n  s.authors = ['kurra']\n  s.files = ['lib/agegem.rb']\nend\n", version)
	if err := os.WriteFile(filepath.Join(dir, "agegem.gemspec"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("gem", "build", "agegem.gemspec")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gem build: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "agegem-"+version+".gem"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
