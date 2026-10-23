package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func pypiDenyEnv(t *testing.T, denied ...string) (*pypiMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newPyPIMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// A denied name is a 403 with a plain-text reason on the index, file and
// metadata routes, without any request to the upstream.
func TestPypiMirrorDeny_RefusesEveryReadRoute(t *testing.T) {
	env, den := pypiDenyEnv(t, "foo")
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	prefix := "/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/"

	for _, path := range []string{
		"/pypi/mirror-a/simple/foo/",
		prefix + "foo-1.0-py3-none-any.whl",
		prefix + "foo-1.0-py3-none-any.whl.metadata",
		prefix + "foo-0.9.tar.gz",
		prefix + "foo-0.9.tar.gz.asc",
	} {
		rec := env.get(path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Fatalf("GET %s: Content-Type = %q, want application/problem+json (the shape pip and uv read)", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "reserved by a hosted registry") {
			t.Fatalf("GET %s: body %q does not say the name is reserved", path, body)
		}
		if strings.Contains(body, "t1") || strings.Contains(body, "mirror-a") {
			t.Fatalf("GET %s: body %q names a tenant or registry", path, body)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("a denied name reached the upstream %d times", env.a.totalHits())
	}

	// The lookup is tenant-scoped, made for pypi with the normalized name and
	// the registry's addressing.
	if len(den.calls) == 0 {
		t.Fatal("no deny lookup was made")
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(ecosystem.PyPI) || c.name != "foo" || c.addressing != registries.AddressingPath {
			t.Fatalf("unexpected deny lookup %+v", c)
		}
	}
}

// A non-normalized spelling is redirected first, so the lookup always sees
// the normalized name.
func TestPypiMirrorDeny_UsesTheNormalizedName(t *testing.T) {
	env, den := pypiDenyEnv(t, "foo-bar")
	rec := env.get("/pypi/mirror-a/simple/Foo_Bar/")
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301", rec.Code)
	}
	if rec := env.get(rec.Header().Get("Location")); rec.Code != http.StatusForbidden {
		t.Fatalf("redirect target: status = %d, want 403", rec.Code)
	}
	for _, c := range den.calls {
		if c.name != "foo-bar" {
			t.Fatalf("lookup for %q, want the normalized name", c.name)
		}
	}
}

// Denying a name also blocks what the mirror cached before the denial: the
// file, and the index, which is not served stale either.
func TestPypiMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := pypiDenyEnv(t)
	rec := env.get("/pypi/mirror-a/simple/foo/")
	route := fileRoutes(t, rec.Body.Bytes())["foo-1.0-py3-none-any.whl"]
	if rec.Code != http.StatusOK {
		t.Fatalf("index before the denial: status = %d", rec.Code)
	}
	if rec := env.get(route); rec.Code != http.StatusOK {
		t.Fatalf("file before the denial: status = %d", rec.Code)
	}
	// Both are cached now; take the upstream away so only a copy could answer.
	env.a.index.Close()
	env.a.files.Close()

	den.setDenied("foo")
	for _, path := range []string{"/pypi/mirror-a/simple/foo/", route, route + ".metadata"} {
		if rec := env.get(path); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s after the denial: status = %d, want 403 (a cached copy must not be served)", path, rec.Code)
		}
	}

	// Lifting the denial serves the cached file and the stale index again.
	den.setDenied()
	if rec := env.get(route); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "file-from-a:") {
		t.Fatalf("file after the denial is lifted: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec := env.get("/pypi/mirror-a/simple/foo/"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("index after the denial is lifted: status = %d, stale = %q", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
}

// A file cannot be fetched under another project's path to get around the
// denial of its own project, nor an allowed project's path be used with a
// denied one's file name.
func TestPypiMirrorDeny_FileRouteIsBoundToTheFilename(t *testing.T) {
	env, _ := pypiDenyEnv(t, "bar")
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	base := "/pypi/mirror-a/files/%s/http/" + filesHost + "/packages/aa/"
	path := func(project, file string) string { return strings.Replace(base, "%s", project, 1) + file }

	// bar's own route is denied.
	if rec := env.get(path("bar", "bar-1.0.tar.gz")); rec.Code != http.StatusForbidden {
		t.Fatalf("bar under its own name: status = %d, want 403", rec.Code)
	}
	// bar's file under foo's name is not a file of foo.
	for _, file := range []string{"bar-1.0.tar.gz", "bar-1.0.tar.gz.asc", "bar-1.0-py3-none-any.whl", "bar-1.0-py3-none-any.whl.metadata"} {
		if rec := env.get(path("foo", file)); rec.Code != http.StatusNotFound {
			t.Fatalf("bar's %s under foo: status = %d, want 404", file, rec.Code)
		}
	}
	// A name that is also the start of the denied one's: "bar-baz-1.0.tar.gz"
	// is bar-baz's, not bar's.
	if rec := env.get(path("bar", "bar-baz-1.0.tar.gz")); rec.Code != http.StatusNotFound {
		t.Fatalf("bar-baz's file under bar: status = %d, want 404", rec.Code)
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("a refused file reached the upstream %d times", env.a.totalHits())
	}
}

// A file name that can be read as two projects is refused when either is
// reserved, whichever the path names.
func TestPypiMirrorDeny_AmbiguousFilenameChecksEveryReading(t *testing.T) {
	env, _ := pypiDenyEnv(t, "django-2fa")
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	rec := env.get("/pypi/mirror-a/files/django/http/" + filesHost + "/packages/aa/django-2fa-1.0.tar.gz")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if env.a.totalHits() != 0 {
		t.Fatal("a denied file reached the upstream")
	}
}

// A failed lookup refuses: 502, and nothing reaches the upstream.
func TestPypiMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := pypiDenyEnv(t)
	den.err = errors.New("database down")
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	for _, path := range []string{
		"/pypi/mirror-a/simple/foo/",
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/foo-1.0-py3-none-any.whl",
	} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatal("a request reached the upstream without a deny decision")
	}
}

// With the upstream down, a name that is not denied is still served stale.
func TestPypiMirrorDeny_StaleServeStillWorksForOtherNames(t *testing.T) {
	env, _ := pypiDenyEnv(t, "bar")
	if rec := env.get("/pypi/mirror-a/simple/foo/"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.index.Close()
	rec := env.get("/pypi/mirror-a/simple/foo/")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, stale = %q, want a stale 200", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
	if rec := env.get("/pypi/mirror-a/simple/bar/"); rec.Code != http.StatusForbidden {
		t.Fatalf("denied name: status = %d, want 403", rec.Code)
	}
}
