package api

import (
	"net/http"
	"testing"
)

// A mirror forwards only the allowlisted "-/" paths upstream; any other path
// answers 404 without a request, so the registry credential never reaches an
// endpoint that is not package data.
func TestNpmMirror_DashPathsOutsideAllowlistNeverReachUpstream(t *testing.T) {
	for _, path := range []string{
		"/npm/mirror-a/-/npm/v1/tokens",
		"/npm/mirror-a/-/npm/v1/user",
		"/npm/mirror-a/-/v1/search",
		"/npm/mirror-a/-/user/org.couchdb.user:someone",
		"/npm/mirror-a/-/ping/extra",
		"/npm/mirror-a/-/ping/",
		"/npm/mirror-a/-/",
		"/npm/mirror-a/-/-/ping",
		"/npm/mirror-a/-/%2e%2e/%2e%2e/admin",
		"/npm/mirror-a/-/../admin",
		"/npm/mirror-a/-/ping%3fq=1",
		"/npm/mirror-a/-/ping%23frag",
		"/npm/mirror-a/-/ping%5c..%5cadmin",
		"/npm/mirror-a/-/ping%00",
		"/npm/mirror-a/-/ping%0d%0aX-Evil:1",
	} {
		env := newNpmMirrorEnv(t)
		rec := env.get(path)
		if rec.Code == http.StatusOK || rec.Code >= 500 {
			t.Fatalf("GET %s: status = %d, want a refusal (body: %s)", path, rec.Code, rec.Body.String())
		}
		if n := env.a.hits.Load(); n != 0 {
			t.Fatalf("GET %s reached the upstream %d times (paths %v)", path, n, env.a.sawPaths())
		}
	}
}

// -/ping is the one "-/" path a mirror proxies, with the registry credential.
func TestNpmMirror_PingStillProxied(t *testing.T) {
	env := newNpmMirrorEnv(t)
	rec := env.get("/npm/mirror-a/-/ping")
	if rec.Code != http.StatusNotFound { // the fake upstream has no /-/ping
		t.Fatalf("status = %d, want the upstream's 404 relayed", rec.Code)
	}
	if got := env.a.sawPaths(); len(got) != 1 || got[0] != "/-/ping" {
		t.Fatalf("upstream saw %v, want [/-/ping]", got)
	}
	if got := env.a.sawAuth(); len(got) != 1 || got[0] != "Bearer secret-a" {
		t.Fatalf("upstream auth = %v", got)
	}
}

// Package names and versions that could escape the upstream path are refused
// before any upstream request.
func TestNpmMirror_MetadataPathTricksNeverReachUpstream(t *testing.T) {
	for _, path := range []string{
		"/npm/mirror-a/..",
		"/npm/mirror-a/%2e%2e",
		"/npm/mirror-a/@acme/%2e%2e",
		"/npm/mirror-a/@acme/..",
		"/npm/mirror-a/lodash/..",
		"/npm/mirror-a/lodash/%2e%2e",
		"/npm/mirror-a/lodash%3fx=1",
		"/npm/mirror-a/lodash%23x",
		"/npm/mirror-a/lodash%5cx",
		"/npm/mirror-a/lodash%00",
		"/npm/mirror-a/lodash%0a",
		"/npm/mirror-a/lodash%252e%252e",
		"/npm/mirror-a/lodash/1.0.0%3fx=1",
		"/npm/mirror-a/lodash/1.0.0%5c..",
		"/npm/mirror-a/lodash//1.0.0",
		"/npm/mirror-a/@acme//widget",
		"/npm/mirror-a/@/widget",
		"/npm/mirror-a/@acme/wid%20get",
		"/npm/mirror-a/-",
	} {
		env := newNpmMirrorEnv(t)
		rec := env.get(path)
		if rec.Code == http.StatusOK || rec.Code >= 500 {
			t.Fatalf("GET %s: status = %d, want a refusal (body: %s)", path, rec.Code, rec.Body.String())
		}
		if n := env.a.hits.Load(); n != 0 {
			t.Fatalf("GET %s reached the upstream %d times (paths %v)", path, n, env.a.sawPaths())
		}
	}
}

// Real package paths keep working.
func TestNpmMirror_MetadataPathsStillServed(t *testing.T) {
	env := newNpmMirrorEnv(t)
	for _, path := range []string{
		"/npm/mirror-a/lodash",
		"/npm/mirror-a/lodash/1.0.0",
		"/npm/mirror-a/@acme/widget",
		"/npm/mirror-a/%40acme%2Fwidget",
		"/npm/mirror-a/@acme/widget/1.0.0",
	} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
}

// "/@s/p/-/p-1.0.tgz" and "/@s/-/p/p-1.0.tgz" share one storage key, so only
// the first, whose name is the package's, may be served; the second must not
// get around a denial of @acme/widget by presenting the name "@acme".
func TestNpmMirror_AmbiguousTarballSplitIsRefused(t *testing.T) {
	env := newNpmMirrorEnv(t)
	den := &fakeMirrorDenier{}
	env.deps.MirrorDenier = den

	const legit = "/npm/mirror-a/@acme/widget/-/widget-1.0.0.tgz"
	const split = "/npm/mirror-a/@acme/-/widget/widget-1.0.0.tgz"
	if rec := env.get(legit); rec.Code != http.StatusOK || rec.Body.String() != "bytes-from-a" {
		t.Fatalf("legitimate form: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	// Only the cache could answer from here on.
	env.a.srv.Close()

	if rec := env.get(split); rec.Code != http.StatusNotFound {
		t.Fatalf("split form with the copy cached: status = %d, want 404 (body: %q)", rec.Code, rec.Body.String())
	}

	den.setDenied("@acme/widget")
	if rec := env.get(split); rec.Code != http.StatusNotFound {
		t.Fatalf("split form with the package denied: status = %d, want 404 (body: %q)", rec.Code, rec.Body.String())
	}
	if rec := env.get(legit); rec.Code != http.StatusForbidden {
		t.Fatalf("legitimate form with the package denied: status = %d, want 403", rec.Code)
	}
}

// Tarball paths whose name or file does not fit the package are refused
// before the cache or the upstream is touched.
func TestNpmMirror_MalformedTarballPathsAreRefused(t *testing.T) {
	for _, path := range []string{
		"/npm/mirror-a/@acme/-/widget/widget-1.0.0.tgz",
		"/npm/mirror-a/lodash/-/widget-1.0.0.tgz",
		"/npm/mirror-a/lodash/-/lodash-1.0.0",
		"/npm/mirror-a/lodash/-/lodash-.tgz",
		"/npm/mirror-a/lodash/-/lodash.tgz",
		"/npm/mirror-a/lodash/-/sub/lodash-1.0.0.tgz",
		"/npm/mirror-a/lodash/-/lodash-1.0.0.tgz/-/lodash-1.0.0.tgz",
		"/npm/mirror-a/@acme/widget/extra/-/widget-1.0.0.tgz",
		"/npm/mirror-a/lodash/extra/-/extra-1.0.0.tgz",
		"/npm/mirror-a/@acme/-/-/widget-1.0.0.tgz",
		"/npm/mirror-a/@/widget/-/widget-1.0.0.tgz",
		"/npm/mirror-a/lodash/-/lodash-1.0.0%3f.tgz",
		"/npm/mirror-a/lodash/-/lodash-1.0.0%5c.tgz",
		"/npm/mirror-a/lodash/-/lodash-1.0.0%00.tgz",
	} {
		env := newNpmMirrorEnv(t)
		rec := env.get(path)
		if rec.Code == http.StatusOK || rec.Code >= 500 {
			t.Fatalf("GET %s: status = %d, want a refusal", path, rec.Code)
		}
		if n := env.a.hits.Load(); n != 0 {
			t.Fatalf("GET %s reached the upstream %d times (paths %v)", path, n, env.a.sawPaths())
		}
	}
}

func TestNpmValidTarball(t *testing.T) {
	for _, tc := range []struct {
		name, tarball string
		want          bool
	}{
		{"lodash", "lodash-4.17.21.tgz", true},
		{"@acme/widget", "widget-1.0.0-beta.1+build.5.tgz", true},
		{"@acme/widget", "acme-widget-1.0.0.tgz", false},
		{"@acme", "widget/widget-1.0.0.tgz", false},
		{"@acme", "widget-1.0.0.tgz", false},
		{"a/b", "b-1.0.0.tgz", false},
		{"lodash", "lodash-1.0.0.zip", false},
		{"lodash", "lodash-.tgz", false},
		{"lodash", "../lodash-1.0.0.tgz", false},
	} {
		if got := validNpmTarball(tc.name, tc.tarball); got != tc.want {
			t.Errorf("validNpmTarball(%q, %q) = %v, want %v", tc.name, tc.tarball, got, tc.want)
		}
	}
}
