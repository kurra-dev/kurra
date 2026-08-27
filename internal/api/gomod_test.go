package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
	gomodreg "github.com/therealgambo/cachegate/internal/registry/gomod"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	"github.com/therealgambo/cachegate/internal/usage"
)

// gomodFakeUsageStore discards RecordRequest calls; only this is exercised
// by serveArtifact in these tests. Distinctly named (not reused from other
// ecosystems' _test.go files in this package) so this file stays
// self-contained regardless of concurrent work landing alongside it.
type gomodFakeUsageStore struct{}

func (gomodFakeUsageStore) RecordRequest(ctx context.Context, tenantID, projectID, ecosystem string, bytes int64, hit bool) error {
	return nil
}
func (gomodFakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

func goModWithTestPrincipal(r *http.Request) *http.Request {
	p := auth.Principal{TenantID: "t1", ProjectID: "p1"}
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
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

	orig := gomodUpstream
	gomodUpstream = upstream.URL
	defer func() { gomodUpstream = orig }()

	deps := Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/go/github.com/pkg/errors/@latest", nil)
		req.SetPathValue("module", "github.com/pkg/errors/@latest")
		req = goModWithTestPrincipal(req)
		rec := httptest.NewRecorder()
		handler(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("@latest request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("@latest request %d: Content-Type = %q", i, ct)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/go/github.com/pkg/errors/@v/list", nil)
	req.SetPathValue("module", "github.com/pkg/errors/@v/list")
	req = goModWithTestPrincipal(req)
	rec := httptest.NewRecorder()
	handler(rec, req)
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

	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	deps := Deps{Gateway: cache.New(reg, store), Usage: gomodFakeUsageStore{}}
	handler := goModHandler(deps)

	const modPath = "github.com/pkg/errors/@v/v0.9.1.zip"
	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/go/"+modPath, nil)
		req.SetPathValue("module", modPath)
		req = goModWithTestPrincipal(req)
		rec := httptest.NewRecorder()
		handler(rec, req)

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
	req.SetPathValue("module", "github.com/pkg/errors")
	req = goModWithTestPrincipal(req)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
