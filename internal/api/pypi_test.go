package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	pypireg "github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// withPyPITestContext puts a principal and a pypi mirror registry (slug
// "pypi", upstream upstreamURL) on c, as the auth and registry middleware do.
func withPyPITestContext(c *gin.Context, upstreamURL string) {
	withPyPITestContextCredential(c, upstreamURL, "")
}

func withPyPITestContextCredential(c *gin.Context, upstreamURL, credentialID string) {
	withTestPrincipal(c)
	c.Set(registryContextKey, registries.Registry{
		ID: "reg-pypi", TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "pypi",
		Addressing: registries.AddressingPath, UpstreamURL: upstreamURL, UpstreamCredentialID: credentialID,
	})
}

func TestPypiSimpleHandler_LiveProxiedAndRewritten(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if r.URL.Path != "/simple/left-pad/" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); !strings.HasPrefix(got, "application/vnd.pypi.simple.v1+json") {
			t.Errorf("Accept header = %q", got)
		}
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write([]byte(`{"files":[{"url":"https://files.pythonhosted.org/packages/left-pad-1.0.0.tar.gz"}]}`))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(pypireg.New())
	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: &usagetest.Store{}, UpstreamHTTPClient: upstream.Client()}
	handler := pypiSimpleHandler(deps)

	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/pypi/simple/left-pad/", nil)
		req.Host = "kurra.example"
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "name", Value: "left-pad"}}
		withPyPITestContext(c, upstream.URL)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "http://kurra.example/pypi/pypi/files/left-pad/https/files.pythonhosted.org/packages/left-pad-1.0.0.tar.gz") {
			t.Fatalf("request %d: file url not rewritten: %s", i, rec.Body.String())
		}
	}

	if upstreamCalls != 2 {
		t.Fatalf("expected the simple index to be live-proxied on every request, got %d upstream calls", upstreamCalls)
	}
}

// TestPypiSimpleHandler_RewriteFailureIs502 checks that an index kurra
// can't rewrite is a 502, never the raw upstream body.
func TestPypiSimpleHandler_RewriteFailureIs502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write([]byte(`{"files":"https://files.pythonhosted.org/packages/left-pad-1.0.0.tar.gz"`))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(pypireg.New())
	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: &usagetest.Store{}, UpstreamHTTPClient: upstream.Client()}

	req := httptest.NewRequest(http.MethodGet, "/pypi/simple/left-pad/", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "name", Value: "left-pad"}}
	withPyPITestContext(c, upstream.URL)
	callHandler(c, pypiSimpleHandler(deps))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "files.pythonhosted.org") {
		t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
	}
}

func TestPypiSimpleHandler_UsesRegistryCredential(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write([]byte(`{"files":[]}`))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(pypireg.New())

	gw := cache.New(reg, nil)
	creds := &fakeUpstreamCreds{}
	creds.put("t1", "cred-1", "basic", "pypi-token")
	creds.creds["t1/cred-1"] = upstreamcred.Resolved{
		Credential: upstreamcred.Credential{ID: "cred-1", TenantID: "t1", Scheme: "basic", Username: "deploy"},
		Secret:     "pypi-token",
	}
	gw.UpstreamCredentials = creds

	deps := Deps{Registry: reg, Gateway: gw, Usage: &usagetest.Store{}, UpstreamHTTPClient: upstream.Client()}
	handler := pypiSimpleHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/pypi/simple/left-pad/", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "name", Value: "left-pad"}}
	withPyPITestContextCredential(c, upstream.URL, "cred-1")
	callHandler(c, handler)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if !gotOK || gotUser != "deploy" || gotPass != "pypi-token" {
		t.Fatalf("expected the registry's credential to be attached, got user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestPypiSimpleHandler_RateLimitsUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write([]byte(`{"files":[]}`))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(pypireg.New())

	// burst 1: the second request (a different package, so it can't be
	// served by pypiSimpleHandler's own per-name coalescing) must wait for
	// a new token from the same per-upstream bucket a file download would
	// use.
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(10, 1))
	deps := Deps{Registry: reg, Gateway: gw, Usage: &usagetest.Store{}, UpstreamHTTPClient: upstream.Client()}
	handler := pypiSimpleHandler(deps)

	start := time.Now()
	req1 := httptest.NewRequest(http.MethodGet, "/pypi/simple/left-pad/", nil)
	rec1 := httptest.NewRecorder()
	c1 := newTestContext(rec1, req1)
	c1.Params = gin.Params{{Key: "name", Value: "left-pad"}}
	withPyPITestContext(c1, upstream.URL)
	callHandler(c1, handler)
	if rec1.Code != http.StatusOK {
		t.Fatalf("request 1: status = %d, body = %q", rec1.Code, rec1.Body.String())
	}
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("first (burst) request took %v, want near-instant", elapsed)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/pypi/simple/requests/", nil)
	rec2 := httptest.NewRecorder()
	c2 := newTestContext(rec2, req2)
	c2.Params = gin.Params{{Key: "name", Value: "requests"}}
	withPyPITestContext(c2, upstream.URL)
	callHandler(c2, handler)
	if rec2.Code != http.StatusOK {
		t.Fatalf("request 2: status = %d, body = %q", rec2.Code, rec2.Body.String())
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Fatalf("second (rate-limited) request took only %v, want to have waited for a new token", elapsed)
	}
}

// TestPypiFileHandler_RejectsPathTraversal is a regression test for the
// path-traversal fix: name/path had no ".." check before this fix, unlike
// maven.go/apt.go's own routes.
func TestPypiFileHandler_RejectsPathTraversal(t *testing.T) {
	cases := []struct {
		name string
		pkg  string
		path string
	}{
		{"traversal in path", "somepkg", "../../../etc/passwd"},
		{"traversal in name", "../../etc/passwd", "somefile.tar.gz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/pypi/files/"+tc.pkg+"/"+tc.path, nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "name", Value: tc.pkg}, {Key: "path", Value: "/" + tc.path}}
			withPyPITestContext(c, "http://127.0.0.1:1")
			callHandler(c, pypiFileHandler(Deps{}))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

// pypiNameTestDeps wires a fake upstream that counts every request it
// receives and answers any index with an empty one; it returns its URL for
// the registry row.
func pypiNameTestDeps(t *testing.T) (Deps, *int, string) {
	t.Helper()
	calls := new(int)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Write([]byte(`{"files":[]}`))
	}))
	t.Cleanup(upstream.Close)

	reg := registry.NewManager()
	reg.Register(pypireg.New())
	return Deps{Registry: reg, Gateway: cache.New(reg, storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}, UpstreamHTTPClient: upstream.Client()}, calls, upstream.URL
}

// TestPypiSimpleHandler_RejectsInvalidProjectName covers that a
// name that is not a valid normalized PEP 503 project name is a 404 and
// never reaches the upstream URL or a cache key.
func TestPypiSimpleHandler_RejectsInvalidProjectName(t *testing.T) {
	deps, calls, upstreamURL := pypiNameTestDeps(t)
	for _, name := range []string{
		"..", ".", "../../etc/passwd", "foo/bar", "foo/../bar",
		"foo\x00bar", "foo?x=1", "foo#frag", "foo bar", "foo%2fbar",
		"-foo", "foo-", "_", "naïve",
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/pypi/simple/x/", nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "name", Value: name}}
			withPyPITestContext(c, upstreamURL)
			callHandler(c, pypiSimpleHandler(deps))

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("expected no upstream request, got %d", *calls)
	}
}

// TestPypiSimpleHandler_RedirectsNonNormalizedName checks PEP 503's
// "MAY redirect unnormalized URLs to the canonical normalized URL".
func TestPypiSimpleHandler_RedirectsNonNormalizedName(t *testing.T) {
	deps, calls, upstreamURL := pypiNameTestDeps(t)
	for _, name := range []string{"Foo_Bar", "foo..bar", "FOO.bar", "foo-_-bar"} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/pypi/simple/"+name+"/", nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "name", Value: name}}
			withPyPITestContext(c, upstreamURL)
			callHandler(c, pypiSimpleHandler(deps))

			if rec.Code != http.StatusMovedPermanently {
				t.Fatalf("status = %d, want 301 (body: %s)", rec.Code, rec.Body.String())
			}
			if loc := rec.Header().Get("Location"); loc != "/pypi/pypi/simple/foo-bar/" {
				t.Fatalf("Location = %q, want /pypi/pypi/simple/foo-bar/", loc)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("expected no upstream request, got %d", *calls)
	}
}

// TestPypiSimpleHandler_EcosystemDisabled checks the index route honours
// the tenant's disabled-ecosystem setting like the file route does.
func TestPypiSimpleHandler_EcosystemDisabled(t *testing.T) {
	deps, calls, upstreamURL := pypiNameTestDeps(t)
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"pypi"}}}

	req := httptest.NewRequest(http.MethodGet, "/pypi/simple/left-pad/", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "name", Value: "left-pad"}}
	withPyPITestContext(c, upstreamURL)
	callHandler(c, pypiSimpleHandler(deps))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	if *calls != 0 {
		t.Fatalf("expected no upstream request, got %d", *calls)
	}
}

// TestPypiFileHandler_RejectsInvalidProjectName applies the same name
// grammar to the file route's :name, which keys the deny list and cache.
func TestPypiFileHandler_RejectsInvalidProjectName(t *testing.T) {
	deps, calls, upstreamURL := pypiNameTestDeps(t)
	for _, name := range []string{"foo/bar", "foo\x00bar", "foo?x=1", "foo#frag", "-foo", "naïve"} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/pypi/files/x/https/files.example/packages/aa/bb/foo-1.0.tar.gz", nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "name", Value: name}, {Key: "path", Value: "/https/files.example/packages/aa/bb/foo-1.0.tar.gz"}}
			withPyPITestContext(c, upstreamURL)
			callHandler(c, pypiFileHandler(deps))

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("expected no upstream request, got %d", *calls)
	}
}
