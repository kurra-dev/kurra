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
	"github.com/therealgambo/cachegate/internal/ratelimit"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
	"github.com/therealgambo/cachegate/internal/tenancy"
	"github.com/therealgambo/cachegate/internal/upstream"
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/library/alpine/tags/list" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Docker-Content-Digest", "sha256:should-not-appear-on-a-tags-response")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"name":"library/alpine","tags":["latest"]}`))
	}))
	defer srv.Close()

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)

	ociProxyGet(c, srv.URL, "library/alpine/tags/list", "")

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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://auth.example/token",service="example"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)

	ociProxyGet(c, srv.URL, "library/alpine/manifests/latest", ociAcceptManifests)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if wa := rec.Header().Get("WWW-Authenticate"); wa == "" {
		t.Fatal("expected the upstream's WWW-Authenticate header to be passed through")
	}
}

// --- NewHostRouter (hostname dispatch) + full handler ---------------------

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

// fakeOCIAdapter is a registry.Adapter stub so the cached-path tests never
// touch the network — internal/registry/oci's own Fetch is covered by its
// own package tests.
type fakeOCIAdapter struct {
	ecosystem string
	body      string
	calls     int
	lastArt   registry.Artifact
}

func (f *fakeOCIAdapter) Name() string { return f.ecosystem }

func (f *fakeOCIAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	f.lastArt = art
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

// stubOCIAdapterFactory substitutes a fixed adapter for whatever
// ociMirrorHandler would otherwise construct dynamically, so cached-path
// tests don't need a real upstream registry. Returns a restore func.
func stubOCIAdapterFactory(t *testing.T, a registry.Adapter) {
	t.Helper()
	orig := ociAdapterFactory
	ociAdapterFactory = func(ecosystem, upstreamHost string) registry.Adapter { return a }
	t.Cleanup(func() { ociAdapterFactory = orig })
}

// fakeUpstreamStore is an in-memory upstream.Store, keyed by hostname.
type fakeUpstreamStore struct {
	byHostname map[string]upstream.Upstream
}

func newFakeUpstreamStore() *fakeUpstreamStore {
	return &fakeUpstreamStore{byHostname: make(map[string]upstream.Upstream)}
}

func (f *fakeUpstreamStore) CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (upstream.Upstream, error) {
	u := upstream.Upstream{ID: "u1", TenantID: tenantID, Name: name, Hostname: hostname, UpstreamHost: upstreamHost, Ecosystem: ecosystem}
	f.byHostname[hostname] = u
	return u, nil
}

func (f *fakeUpstreamStore) GetUpstreamByHostname(ctx context.Context, hostname string) (upstream.Upstream, error) {
	u, ok := f.byHostname[hostname]
	if !ok {
		return upstream.Upstream{}, upstream.ErrNotFound
	}
	return u, nil
}

func (f *fakeUpstreamStore) ListUpstreams(ctx context.Context, tenantID string) ([]upstream.Upstream, error) {
	return nil, nil
}

func (f *fakeUpstreamStore) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	return nil
}

func newOCITestDeps(t *testing.T) (Deps, *fakeUpstreamStore, *fakeOCIUsageStore) {
	t.Helper()
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}
	reg := registry.NewManager()
	usageStore := &fakeOCIUsageStore{}
	upstreams := newFakeUpstreamStore()

	deps := Deps{
		Registry:             reg,
		Gateway:              cache.New(reg, store),
		Tokens:               &fakeOCITokenStore{validToken: "cg_test", principal: auth.Principal{TenantID: "t1", ProjectID: "p1"}},
		Upstreams:            upstreams,
		Usage:                usageStore,
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	return deps, upstreams, usageStore
}

func TestNewHostRouter_BlobCachedOnSecondRequest(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())

	do := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
		req.Host = "mirror.test"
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
	if len(usageStore.calls) != 2 || usageStore.calls[0] != "docker" || usageStore.calls[1] != "docker" {
		t.Fatalf("unexpected usage calls: %v", usageStore.calls)
	}
}

// TestNewHostRouter_ArtifactCarriesUpstreamID checks that the resolved
// upstream row's ID reaches the served registry.Artifact — cache.Gateway
// needs it to keep two different upstreams' cache entries and credential
// lookups apart (see internal/registry.Artifact.UpstreamID's doc comment).
func TestNewHostRouter_ArtifactCarriesUpstreamID(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{ID: "up-123", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if adapter.lastArt.UpstreamID != "up-123" {
		t.Fatalf("expected UpstreamID %q on the served artifact, got %q", "up-123", adapter.lastArt.UpstreamID)
	}
}

func TestNewHostRouter_ManifestByDigestCached(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["helm-mirror.test"] = upstream.Upstream{Ecosystem: "helm", UpstreamHost: "ghcr.io"}

	router := NewHostRouter(deps, http.NotFoundHandler())

	req := httptest.NewRequest(http.MethodGet, "/v2/myorg/mychart/manifests/sha256:bbbb", nil)
	req.Host = "helm-mirror.test"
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

func TestNewHostRouter_ProbeReachableAtRoot(t *testing.T) {
	// The whole point of NewHostRouter: a real client addresses
	// "<host>/v2/" directly, with no path prefix.
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{Ecosystem: "docker", UpstreamHost: "127.0.0.1:0"}

	router := NewHostRouter(deps, http.NotFoundHandler())

	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Host = "mirror.test"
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

func TestNewHostRouter_UnmatchedHostFallsThrough(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	fallbackHit := false
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHit = true
		w.WriteHeader(http.StatusTeapot)
	})
	router := NewHostRouter(deps, fallback)

	req := httptest.NewRequest(http.MethodGet, "/npm/left-pad", nil)
	req.Host = "unrelated.example"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if !fallbackHit {
		t.Fatal("expected an unrelated Host to fall through to fallback")
	}
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want fallback's 418", rec.Code)
	}
}

func TestWithOCIAuth_RejectsMissingToken(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := NewHostRouter(deps, http.NotFoundHandler())

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
	req.Host = "mirror.test"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestWithOCIAuth_RejectsWrongScheme(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = upstream.Upstream{Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := NewHostRouter(deps, http.NotFoundHandler())

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaa", nil)
	req.Host = "mirror.test"
	req.SetBasicAuth("x", "cg_test") // OCI wants Bearer, not Basic
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
