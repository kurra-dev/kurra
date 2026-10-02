package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	gomodreg "github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/usage"
)

// gomodFakeUsageStore discards RecordRequest calls; only this is exercised
// by serveArtifact in these tests. Distinctly named (not reused from other
// ecosystems' _test.go files in this package) so this file stays
// self-contained regardless of concurrent work landing alongside it.
type gomodFakeUsageStore struct{}

func (gomodFakeUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return nil
}
func (gomodFakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

// withTestGoMirror stands in for the auth and registry-resolution
// middleware: a principal of tenant t1 and a Go mirror registry.
func withTestGoMirror(c *gin.Context) {
	withTestPrincipal(c)
	c.Set(registryContextKey, registries.Registry{
		ID: "reg-go", TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "go-proxy", Addressing: registries.AddressingPath,
	})
}

func TestSplitGoModFile(t *testing.T) {
	cases := []struct {
		file    string
		version string
		ext     string
		ok      bool
	}{
		{"v1.2.3.info", "v1.2.3", "info", true},
		{"v1.2.3.mod", "v1.2.3", "mod", true},
		{"v1.2.3.zip", "v1.2.3", "zip", true},
		{"v0.0.0-20230101000000-abcdef123456.info", "v0.0.0-20230101000000-abcdef123456", "info", true},
		{"v1.2.3.ziphash", "", "", false},
		{"garbage", "", "", false},
	}
	for _, c := range cases {
		version, ext, ok := splitGoModFile(c.file)
		if version != c.version || ext != c.ext || ok != c.ok {
			t.Errorf("splitGoModFile(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.file, version, ext, ok, c.version, c.ext, c.ok)
		}
	}
}

func TestGoModHandler_LatestAndListLiveProxied(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		switch r.URL.Path {
		case "/github.com/pkg/errors/@latest":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"Version":"v0.9.1","Time":"2020-01-14T19:47:44Z"}`))
		case "/github.com/pkg/errors/@v/list":
			w.Write([]byte("v0.8.0\nv0.9.0\nv0.9.1\n"))
		default:
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
	}))
	defer upstream.Close()

	adapter := &gomodreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/go/github.com/pkg/errors/@latest", nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "module", Value: "/github.com/pkg/errors/@latest"}}
		withTestGoMirror(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("@latest request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("@latest request %d: Content-Type = %q", i, ct)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/go/github.com/pkg/errors/@v/list", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "module", Value: "/github.com/pkg/errors/@v/list"}}
	withTestGoMirror(c)
	callHandler(c, handler)
	if rec.Code != http.StatusOK || rec.Body.String() != "v0.8.0\nv0.9.0\nv0.9.1\n" {
		t.Fatalf("@v/list: status = %d, body = %q", rec.Code, rec.Body.String())
	}

	if upstreamCalls != 3 {
		t.Fatalf("expected @latest/@v/list to be live-proxied on every request, got %d upstream calls", upstreamCalls)
	}
}

func TestGoModHandler_VersionContentCachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if r.URL.Path != "/github.com/pkg/errors/@v/v0.9.1.zip" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte("zip-bytes"))
	}))
	defer upstream.Close()

	adapter := &gomodreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	const modPath = "github.com/pkg/errors/@v/v0.9.1.zip"
	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/go/"+modPath, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "module", Value: "/" + modPath}}
		withTestGoMirror(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "zip-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}

func TestGoModHandler_UnrecognizedSuffix404s(t *testing.T) {
	deps := Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/go/github.com/pkg/errors", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "module", Value: "/github.com/pkg/errors"}}
	withTestGoMirror(c)
	callHandler(c, handler)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestGoModHandler_RejectsPathTraversal is a regression test for the
// path-traversal fix (Finding 10, the 2026-09-22 security audit):
// module legitimately contains "/" (a real module path), so only ".."
// is rejected — both module and version flow into a storage key.
// TestGoModHandler_UpstreamNotFoundPassthrough pins that an upstream
// 404/410 on .info/.mod/.zip is relayed (GOPROXY=a,b falls through only
// on those), while any other upstream failure stays 502.
func TestGoModHandler_UpstreamNotFoundPassthrough(t *testing.T) {
	for _, tc := range []struct{ upstream, want int }{
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusGone, http.StatusGone},
		{http.StatusInternalServerError, http.StatusBadGateway},
		{http.StatusForbidden, http.StatusBadGateway},
	} {
		t.Run(http.StatusText(tc.upstream), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.upstream)
			}))
			defer upstream.Close()
			reg := registry.NewManager()
			reg.Register(&gomodreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
			handler := goModHandler(Deps{Gateway: cache.New(reg, memstore.New()), Usage: gomodFakeUsageStore{}})

			for _, file := range []string{"v1.0.0.info", "v1.0.0.mod", "v1.0.0.zip"} {
				req := httptest.NewRequest(http.MethodGet, "/go/example.com/m/@v/"+file, nil)
				rec := httptest.NewRecorder()
				c := newTestContext(rec, req)
				c.Params = gin.Params{{Key: "module", Value: "/example.com/m/@v/" + file}}
				withTestGoMirror(c)
				callHandler(c, handler)
				if rec.Code != tc.want {
					t.Fatalf("%s: status = %d, want %d", file, rec.Code, tc.want)
				}
			}
		})
	}
}

func TestGoModHandler_RejectsPathTraversal(t *testing.T) {
	deps := Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	cases := []struct {
		name       string
		modulePath string
	}{
		{"traversal in module", "/../../etc/passwd/@v/v1.0.0.zip"},
		{"traversal in version", "/github.com/pkg/errors/@v/../../v1.0.0.zip"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// c.Params is set directly (bypassing gin's router/URL
			// decoding), so modulePath is used exactly as written above —
			// a literal ".." the way it would already look by the time a
			// real request's percent-encoding has been decoded.
			req := httptest.NewRequest(http.MethodGet, "/go"+tc.modulePath, nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "module", Value: tc.modulePath}}
			withTestGoMirror(c)
			callHandler(c, handler)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

// goModNameTestRouter serves goModHandler through a real gin engine, so
// percent-decoding (go sends "!" as %21) happens as it does in production.
// It returns the router and the upstream paths requested so far.
func goModNameTestRouter(t *testing.T) (*gin.Engine, *[]string) {
	t.Helper()
	paths := &[]string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.URL.RawQuery != "" {
			p += "?" + r.URL.RawQuery
		}
		*paths = append(*paths, p)
		w.Write([]byte(`{"Version":"v1.0.0"}`))
	}))
	t.Cleanup(upstream.Close)

	adapter := &gomodreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)
	deps := Deps{Registry: reg, Gateway: cache.New(reg, memstore.New()), Usage: gomodFakeUsageStore{}}

	engine := gin.New()
	engine.GET("/go/:slug/*module", func(c *gin.Context) { withTestGoMirror(c) }, goModHandler(deps))
	return engine, paths
}

// TestGoModHandler_RejectsInvalidModuleOrVersion covers that module
// paths and versions are unescaped and checked against the Go module
// rules before they reach the upstream URL or a cache key.
func TestGoModHandler_RejectsInvalidModuleOrVersion(t *testing.T) {
	router, paths := goModNameTestRouter(t)
	for _, p := range []string{
		"/go/go-proxy/github.com/foo/bar%3Fx=1/@v/v1.0.0.zip",
		"/go/go-proxy/github.com/foo/bar%23x/@v/v1.0.0.info",
		"/go/go-proxy/github.com/foo/bar%3Fx=1/@v/list",
		"/go/go-proxy/github.com/foo/bar%23x/@latest",
		"/go/go-proxy/%2e%2e/%2e%2e/etc/@latest",
		"/go/go-proxy/github.com//bar/@v/v1.0.0.mod",
		"/go/go-proxy/github.com/foo//@v/list",
		"/go/go-proxy/github.com/Foo/bar/@v/v1.0.0.mod",
		"/go/go-proxy/github.com/foo/bar!/@v/v1.0.0.mod",
		"/go/go-proxy/github.com/foo/b%00ar/@v/v1.0.0.mod",
		"/go/go-proxy/github.com/foo/b%20ar/@latest",
		"/go/go-proxy/github.com/foo/bar/@v/v1.0.0%3Fx.info",
		"/go/go-proxy/github.com/foo/bar/@v/v1.0.0%00.info",
		"/go/go-proxy/github.com/foo/bar/@v/V1.0.0.mod",
		"/go/go-proxy/github.com/foo/bar/@v/master.zip",
		"/go/go-proxy/github.com/foo/bar/@v/v1.0.zip",
		"/go/go-proxy/github.com/foo/bar/@v/v1.0.0+build.mod",
	} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
	if len(*paths) != 0 {
		t.Fatalf("expected no upstream request, got %v", *paths)
	}
}

// TestGoModHandler_AcceptsEscapedModuleAndVersion checks the valid wire
// forms still reach the upstream, escaped exactly as the go tool sent them.
func TestGoModHandler_AcceptsEscapedModuleAndVersion(t *testing.T) {
	cases := []struct{ req, upstream string }{
		{"/go/go-proxy/github.com/!burnt!sushi/toml/@v/v1.0.0.info", "/github.com/!burnt!sushi/toml/@v/v1.0.0.info"},
		{"/go/go-proxy/github.com/foo/bar/@v/v1.0.0-%21r%21c1.info", "/github.com/foo/bar/@v/v1.0.0-!r!c1.info"},
		{"/go/go-proxy/github.com/foo/bar/@v/v1.0.0-%21r%21c1.mod", "/github.com/foo/bar/@v/v1.0.0-!r!c1.mod"},
		{"/go/go-proxy/github.com/docker/docker/@v/v20.10.24+incompatible.mod", "/github.com/docker/docker/@v/v20.10.24+incompatible.mod"},
		{"/go/go-proxy/github.com/foo/bar/@v/v0.0.0-20230101000000-abcdef123456.zip", "/github.com/foo/bar/@v/v0.0.0-20230101000000-abcdef123456.zip"},
		{"/go/go-proxy/github.com/foo/bar/@v/master.info", "/github.com/foo/bar/@v/master.info"},
		{"/go/go-proxy/golang.org/x/@v/list", "/golang.org/x/@v/list"},
		{"/go/go-proxy/github.com/!burnt!sushi/toml/@latest", "/github.com/!burnt!sushi/toml/@latest"},
	}
	for _, tc := range cases {
		t.Run(tc.req, func(t *testing.T) {
			router, paths := goModNameTestRouter(t)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.req, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			if len(*paths) != 1 || (*paths)[0] != tc.upstream {
				t.Fatalf("upstream paths = %v, want [%s]", *paths, tc.upstream)
			}
		})
	}
}
