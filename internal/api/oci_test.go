package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/usage"
)

// --- ociParsePath / ociIsDigest -------------------------------------------

func TestOCIParsePath(t *testing.T) {
	cases := []struct {
		name string
		path string
		want ociParsedPath
		ok   bool
	}{
		{"probe", "", ociParsedPath{kind: ociKindProbe}, true},
		{
			"manifest by tag", "library/alpine/manifests/latest",
			ociParsedPath{kind: ociKindManifests, repo: "library/alpine", ref: "latest"}, true,
		},
		{
			"manifest by digest", "library/alpine/manifests/sha256:abcd",
			ociParsedPath{kind: ociKindManifests, repo: "library/alpine", ref: "sha256:abcd"}, true,
		},
		{
			"nested repo name", "homebrew/core/curl/manifests/1.2.3",
			ociParsedPath{kind: ociKindManifests, repo: "homebrew/core/curl", ref: "1.2.3"}, true,
		},
		{
			"blob", "library/alpine/blobs/sha256:ffff",
			ociParsedPath{kind: ociKindBlobs, repo: "library/alpine", ref: "sha256:ffff"}, true,
		},
		{
			"tags list", "library/alpine/tags/list",
			ociParsedPath{kind: ociKindTags, repo: "library/alpine"}, true,
		},
		{"malformed", "library/alpine", ociParsedPath{}, false},
		{"empty ref", "library/alpine/manifests/", ociParsedPath{}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ociParsePath(c.path)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !c.ok {
				return
			}
			if got != c.want {
				t.Fatalf("ociParsePath(%q) = %+v, want %+v", c.path, got, c.want)
			}
		})
	}
}

func TestOCIIsDigest(t *testing.T) {
	if !ociIsDigest("sha256:abcd") {
		t.Fatal("expected sha256:abcd to be recognized as a digest")
	}
	if ociIsDigest("latest") {
		t.Fatal("expected latest to be recognized as a tag, not a digest")
	}
	if ociIsDigest("1.2.3") {
		t.Fatal("expected 1.2.3 to be recognized as a tag, not a digest")
	}
}

// --- ociProxyGet (live-proxy path: probe / tags / tag-manifest) -----------

func TestOCIProxyGet_CopiesStatusHeadersAndBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/library/alpine/tags/list" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Docker-Content-Digest", "sha256:should-not-appear-on-a-tags-response")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"name":"library/alpine","tags":["latest"]}`))
	}))
	defer upstream.Close()

	req := httptest.NewRequest(http.MethodGet, "/oci/docker/whatever/v2/library/alpine/tags/list", nil)
	rec := httptest.NewRecorder()

	ociProxyGet(rec, req, upstream.URL, "library/alpine/tags/list", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if body := rec.Body.String(); body != `{"name":"library/alpine","tags":["latest"]}` {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestOCIProxyGet_PassesThroughUpstreamStatus(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://auth.example/token",service="example"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	req := httptest.NewRequest(http.MethodGet, "/oci/docker/whatever/v2/library/alpine/manifests/latest", nil)
	rec := httptest.NewRecorder()

	ociProxyGet(rec, req, upstream.URL, "library/alpine/manifests/latest", ociAcceptManifests)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if wa := rec.Header().Get("WWW-Authenticate"); wa == "" {
		t.Fatal("expected the upstream's WWW-Authenticate header to be passed through")
	}
}

// --- withOCIAuth + full handler (cached path: blob / manifest-by-digest) --

// fakeOCITokenStore accepts exactly one plaintext token and resolves it to
// a fixed principal; anything else fails verification.
type fakeOCITokenStore struct {
	validToken string
	principal  auth.Principal
}

func (f *fakeOCITokenStore) CreateToken(ctx context.Context, tenantID, projectID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}

func (f *fakeOCITokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}

func (f *fakeOCITokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }

// fakeOCIUsageStore records RecordRequest calls in memory.
type fakeOCIUsageStore struct {
	calls []string
}

func (f *fakeOCIUsageStore) RecordRequest(ctx context.Context, tenantID, projectID, ecosystem string, bytes int64, hit bool) error {
	f.calls = append(f.calls, ecosystem)
	return nil
}

func (f *fakeOCIUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeOCIAdapter is a registry.Adapter stub so the cached-path test never
// touches the network — internal/registry/oci's own Fetch is covered by
// its own package tests.
type fakeOCIAdapter struct {
	ecosystem string
	body      string
	calls     int
}

func (f *fakeOCIAdapter) Name() string { return f.ecosystem }

func (f *fakeOCIAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

func newOCITestDeps(t *testing.T, ecosystem, body string) (Deps, *fakeOCIAdapter, *fakeOCIUsageStore) {
	t.Helper()
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}
	adapter := &fakeOCIAdapter{ecosystem: ecosystem, body: body}
	reg := registry.NewManager()
	reg.Register(adapter)
	usageStore := &fakeOCIUsageStore{}

	deps := Deps{
		Registry: reg,
		Gateway:  cache.New(reg, store),
		Tokens:   &fakeOCITokenStore{validToken: "cg_test", principal: auth.Principal{TenantID: "t1", ProjectID: "p1"}},
		Usage:    usageStore,
	}
	return deps, adapter, usageStore
}

func TestOCIMirrorRouter_BlobCachedOnSecondRequest(t *testing.T) {
	deps, adapter, usageStore := newOCITestDeps(t, "dockerhub-mirror", "blob-bytes")
	router := NewOCIMirrorRouter("dockerhub-mirror", "registry-1.docker.io", deps)

	do := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
		req.Header.Set("Authorization", "Bearer cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := do()
	if rec.Code != http.StatusOK || rec.Body.String() != "blob-bytes" {
		t.Fatalf("first request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = do()
	if rec.Code != http.StatusOK || rec.Body.String() != "blob-bytes" {
		t.Fatalf("second request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 upstream fetch (second should be a cache hit), got %d", adapter.calls)
	}
	if len(usageStore.calls) != 2 || usageStore.calls[0] != "dockerhub-mirror" || usageStore.calls[1] != "dockerhub-mirror" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}
}

func TestOCIMirrorRouter_ManifestByDigestCached(t *testing.T) {
	deps, adapter, _ := newOCITestDeps(t, "helm-mirror", `{"schemaVersion":2}`)
	router := NewOCIMirrorRouter("helm-mirror", "ghcr.io", deps)

	req := httptest.NewRequest(http.MethodGet, "/v2/myorg/mychart/manifests/sha256:bbbb", nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != `{"schemaVersion":2}` {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
	if adapter.calls != 1 {
		t.Fatalf("expected 1 upstream fetch, got %d", adapter.calls)
	}
}

func TestOCIMirrorRouter_ProbeReachableAtRoot(t *testing.T) {
	// The whole point of NewOCIMirrorRouter: a real client addresses
	// "<host>/v2/" directly, with no path prefix.
	deps, _, _ := newOCITestDeps(t, "dockerhub-mirror", "unused")
	router := NewOCIMirrorRouter("dockerhub-mirror", "127.0.0.1:0", deps)

	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	// Expected to fail to actually reach 127.0.0.1:0 (not a real
	// listener) — what matters is it's routed and attempted (502), not
	// 404 (unrouted) or 401 (auth rejected before routing).
	if rec.Code == http.StatusNotFound || rec.Code == http.StatusUnauthorized {
		t.Fatalf("probe at /v2/ wasn't routed: status = %d", rec.Code)
	}
}

func TestWithOCIAuth_RejectsMissingToken(t *testing.T) {
	deps, _, _ := newOCITestDeps(t, "dockerhub-mirror", "unused")
	router := NewOCIMirrorRouter("dockerhub-mirror", "registry-1.docker.io", deps)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestWithOCIAuth_RejectsWrongScheme(t *testing.T) {
	deps, _, _ := newOCITestDeps(t, "dockerhub-mirror", "unused")
	router := NewOCIMirrorRouter("dockerhub-mirror", "registry-1.docker.io", deps)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
	req.SetBasicAuth("x", "cg_test") // OCI wants Bearer, not Basic
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
