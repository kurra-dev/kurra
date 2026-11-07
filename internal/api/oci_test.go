package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

// --- OCIParsePath / OCIIsDigest -------------------------------------------

func TestOCIParsePath(t *testing.T) {
	cases := []struct {
		name string
		path string
		want OCIParsedPath
		ok   bool
	}{
		{"probe", "", OCIParsedPath{Kind: OCIKindProbe}, true},
		{
			"manifest by tag", "library/alpine/manifests/latest",
			OCIParsedPath{Kind: OCIKindManifests, Repo: "library/alpine", Ref: "latest"}, true,
		},
		{
			"manifest by digest", "library/alpine/manifests/sha256:abcd",
			OCIParsedPath{Kind: OCIKindManifests, Repo: "library/alpine", Ref: "sha256:abcd"}, true,
		},
		{
			"nested repo name", "homebrew/core/curl/manifests/1.2.3",
			OCIParsedPath{Kind: OCIKindManifests, Repo: "homebrew/core/curl", Ref: "1.2.3"}, true,
		},
		{
			"blob", "library/alpine/blobs/sha256:ffff",
			OCIParsedPath{Kind: OCIKindBlobs, Repo: "library/alpine", Ref: "sha256:ffff"}, true,
		},
		{
			"tags list", "library/alpine/tags/list",
			OCIParsedPath{Kind: OCIKindTags, Repo: "library/alpine"}, true,
		},
		{"malformed", "library/alpine", OCIParsedPath{}, false},
		{"empty ref", "library/alpine/manifests/", OCIParsedPath{}, false},
		{"token", "token", OCIParsedPath{Kind: OCIKindToken}, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := OCIParsePath(c.path)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !c.ok {
				return
			}
			if got != c.want {
				t.Fatalf("OCIParsePath(%q) = %+v, want %+v", c.path, got, c.want)
			}
		})
	}
}

func TestOCIIsDigest(t *testing.T) {
	if !OCIIsDigest("sha256:abcd") {
		t.Fatal("expected sha256:abcd to be recognized as a digest")
	}
	if OCIIsDigest("latest") {
		t.Fatal("expected latest to be recognized as a tag, not a digest")
	}
	if OCIIsDigest("1.2.3") {
		t.Fatal("expected 1.2.3 to be recognized as a tag, not a digest")
	}
}

// TestOCIManifestMediaType_PrefersTopLevelOverNestedConfig guards a real
// bug found via live-client verification: a naive "first occurrence of
// mediaType in the body" scan finds the nested config's mediaType instead
// of the envelope's own whenever the top-level one comes after it — and
// a real `helm push`'s generated manifest omits the top-level "mediaType"
// entirely (schemaVersion + config + layers only), so a scan finds
// config's "application/vnd.cncf.helm.config.v1+json" and wrongly serves
// that as the manifest's own Content-Type, which a real OCI client
// (helm/oras) rejects with a mismatch error on the very next pull.
func TestOCIManifestMediaType_PrefersTopLevelOverNestedConfig(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "explicit top-level mediaType wins over nested config's",
			body: `{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"mediaType":"application/vnd.docker.container.image.v1+json"}}`,
			want: "application/vnd.docker.distribution.manifest.v2+json",
		},
		{
			// The actual shape a real `helm push` (Helm v4.2.3, oras-go)
			// generates — confirmed empirically, not hypothetical.
			name: "real helm push manifest with no top-level mediaType defaults to the OCI manifest type",
			body: `{"schemaVersion":2,"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":1},"layers":[{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":2}]}`,
			want: "application/vnd.oci.image.manifest.v1+json",
		},
		{
			// Homebrew's bottle indexes on ghcr.io omit the top-level mediaType.
			name: "index with no top-level mediaType is served as an OCI index",
			body: `{"schemaVersion":2,"manifests":[{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","size":3,"platform":{"architecture":"arm64","os":"darwin"}}]}`,
			want: "application/vnd.oci.image.index.v1+json",
		},
		{
			name: "empty index with no top-level mediaType is still an index",
			body: `{"schemaVersion":2,"manifests":[]}`,
			want: "application/vnd.oci.image.index.v1+json",
		},
		{
			name: "malformed JSON yields no guess at all",
			body: `not json`,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OCIManifestMediaType([]byte(tc.body)); got != tc.want {
				t.Fatalf("OCIManifestMediaType(%s) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

// --- live-proxied routes (tags / tag-manifest / referrers) ------------------

// serveOCIMirrorOf serves req through a Docker mirror registry whose upstream
// is the test server, with the real adapter.
func serveOCIMirrorOf(t *testing.T, upstreamURL string, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	SetAllowPrivateUpstreams(true)
	t.Cleanup(func() { SetAllowPrivateUpstreams(false) })
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(upstreamURL, "http://")}
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	ociTestHostRouter(deps, upstreams).ServeHTTP(rec, req)
	return rec
}

func TestOCIMirror_TagsListForwardsPagingAndRewritesLink(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/library/alpine/tags/list" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Docker-Content-Digest", "sha256:should-not-appear-on-a-tags-response")
		w.Header().Set("Link", `<https://registry-1.docker.io/v2/library/alpine/tags/list?last=3.19&n=1&token=secret>; rel="next"`)
		_, _ = w.Write([]byte(`{"name":"library/alpine","tags":["3.19"]}`))
	}))
	defer srv.Close()

	rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list?n=1&last=3.18&junk=x", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status = %d, Content-Type = %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Body.String() != `{"name":"library/alpine","tags":["3.19"]}` {
		t.Fatalf("body = %s", rec.Body)
	}
	if gotQuery != "last=3.18&n=1" {
		t.Fatalf("upstream query = %q, want only the validated n and last", gotQuery)
	}
	if got, want := rec.Header().Get("Link"), `</v2/library/alpine/tags/list?last=3.19&n=1>; rel="next"`; got != want {
		t.Fatalf("Link = %q, want %q (kurra-relative, no upstream host or token)", got, want)
	}
	if rec.Header().Get("Docker-Content-Digest") != "" {
		t.Fatal("a tags response carries no digest")
	}
}

// n=0 is an empty list with no Link and no upstream call; a bad n or last is a
// 400.
func TestOCIMirror_TagsListPagingValidation(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer srv.Close()

	rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list?n=0", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"name":"library/alpine","tags":[]}` || rec.Header().Get("Link") != "" {
		t.Fatalf("n=0: %d %s Link %q", rec.Code, rec.Body, rec.Header().Get("Link"))
	}
	for _, q := range []string{"n=-1", "n=abc", "last=bad%2Ftag"} {
		rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list?"+q, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, rec.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("%d upstream calls for requests that never reach it", calls)
	}
}

// A referrers request is proxied live with its artifactType filter, and the
// upstream's 404 is passed on as it is so the client falls back to the
// referrers tag schema; an index is never made up.
func TestOCIMirror_ReferrersAreProxiedAndA404PassesThrough(t *testing.T) {
	subject := ociDigestOf("subject")
	var gotPath, gotQuery string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"schemaVersion":2,"manifests":[]}`))
		} else {
			_, _ = w.Write([]byte(`{"errors":[{"code":"NAME_UNKNOWN"}]}`))
		}
	}))
	defer srv.Close()

	rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/referrers/"+subject+"?artifactType=application%2Fvnd.example.sbom&x=y", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.oci.image.index.v1+json" {
		t.Fatalf("status = %d, Content-Type = %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if gotPath != "/v2/library/alpine/referrers/"+subject || gotQuery != "artifactType=application%2Fvnd.example.sbom" {
		t.Fatalf("upstream got %s?%s", gotPath, gotQuery)
	}

	status = http.StatusNotFound
	rec = serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/referrers/"+subject, nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "NAME_UNKNOWN") {
		t.Fatalf("upstream 404: %d %s, want it passed through", rec.Code, rec.Body)
	}

	for _, path := range []string{"/v2/library/alpine/referrers/not-a-digest", "/v2/library/alpine/referrers/" + subject + "?artifactType=nope"} {
		if rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, path, nil)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, rec.Code)
		}
	}
}

// An upstream 401 or 403 is kurra's own credential being refused. A relayed
// challenge would make containerd send the client's kurra credentials to the
// upstream's realm, so it is kurra's own 403 DENIED with no WWW-Authenticate
// and nothing of the upstream's body, on every live and cached route.
func TestOCIMirror_UpstreamAuthFailureNotRelayed(t *testing.T) {
	digest := ociDigestOf("x")
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", `Basic realm="https://auth.example/token"`)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"errors":[{"code":"UNAUTHORIZED","message":"upstream detail"}]}`))
		}))
		for _, path := range []string{
			"/v2/library/alpine/manifests/latest", "/v2/library/alpine/tags/list",
			"/v2/library/alpine/referrers/" + digest, "/v2/library/alpine/manifests/" + digest, "/v2/library/alpine/blobs/" + digest,
		} {
			rec := serveOCIMirrorOf(t, srv.URL, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("upstream %d %s: status = %d, want 403", status, path, rec.Code)
			}
			if wa := rec.Header().Get("WWW-Authenticate"); wa != "" {
				t.Fatalf("upstream %d %s: WWW-Authenticate = %q relayed", status, path, wa)
			}
			if body := rec.Body.String(); !strings.Contains(body, `"DENIED"`) || strings.Contains(body, "upstream detail") {
				t.Fatalf("upstream %d %s: body = %s", status, path, body)
			}
		}
		srv.Close()
	}
}

// TestOCIProxyGetAuthenticated_InsufficientScopeChallengeNotRelayed drives
// the same rule through the real adapter: the upstream keeps answering 401
// with an error="insufficient_scope" challenge naming its own realm
// after kurra's token exchange; the client must not see that realm.
func TestOCIProxyGetAuthenticated_InsufficientScopeChallengeNotRelayed(t *testing.T) {
	SetAllowPrivateUpstreams(true)
	defer SetAllowPrivateUpstreams(false)

	var upstreamSrv *httptest.Server
	upstreamSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"anon-upstream-token"}`))
			return
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="test-upstream",scope="repository:library/alpine:pull",error="insufficient_scope"`, upstreamSrv.URL+"/token"))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstreamSrv.Close()

	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{
		TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(upstreamSrv.URL, "http://"),
	}
	router := ociTestHostRouter(deps, upstreams)

	for _, path := range []string{"/v2/library/alpine/manifests/latest", "/v2/library/alpine/tags/list"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "mirror.test"
		req.Header.Set("Authorization", "Bearer kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403, body: %s", path, rec.Code, rec.Body.String())
		}
		if wa := rec.Header().Get("WWW-Authenticate"); strings.Contains(wa, upstreamSrv.URL) {
			t.Fatalf("%s: upstream realm relayed to the client: %q", path, wa)
		}
	}
}

// --- OCI host handler (hostname dispatch) + full handler ------------------

// fakeOCITokenStore accepts exactly one plaintext token and resolves it to
// a fixed principal; anything else fails verification.
type fakeOCITokenStore struct {
	validToken string
	principal  auth.Principal
}

func (f *fakeOCITokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}

func (f *fakeOCITokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}

func (f *fakeOCITokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }
func (f *fakeOCITokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

// fakeOCIUsageStore records RecordRequest calls in memory. hits is kept
// alongside the pre-existing calls (ecosystem-only) rather than folded
// into a single richer slice, so the tests already asserting on calls
// don't need to change shape too.
type fakeOCIUsageStore struct {
	calls      []string
	hits       []bool
	sizes      []int64
	redirected []bool
}

func (f *fakeOCIUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	f.calls = append(f.calls, ecosystem)
	f.hits = append(f.hits, hit)
	f.sizes = append(f.sizes, bytes)
	f.redirected = append(f.redirected, false)
	return nil
}

func (f *fakeOCIUsageStore) RecordRedirect(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	f.calls = append(f.calls, ecosystem)
	f.hits = append(f.hits, hit)
	f.sizes = append(f.sizes, bytes)
	f.redirected = append(f.redirected, true)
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
	// lastCtx captures the ctx each call actually received — used by
	// TestOCIProxyGetAuthenticated_ThreadsOrgIDIntoContext to confirm
	// netguard.ContextWithOrgID ran before the live fetch, not just
	// before the cached-path Fetch above.
	lastCtx context.Context

	// What the live (metadata) fetch answers: status (200 when zero), a
	// content type, a Link header and an error that replaces the answer.
	status      int
	contentType string
	link        string
	metaErr     error
}

func (f *fakeOCIAdapter) Name() string { return f.ecosystem }

// FetchMetadata implements registry.MetadataAdapter, so a test stubbing
// ociAdapterFactory with this exercises the live-proxied routes (tags/list,
// tag-addressed manifest GET, referrers).
func (f *fakeOCIAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	f.calls++
	f.lastArt = art
	f.lastCtx = ctx
	if f.metaErr != nil {
		return registry.MetadataResult{}, f.metaErr
	}
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return registry.MetadataResult{StatusCode: status, Body: []byte(f.body), ContentType: f.contentType, Link: f.link}, nil
}

func (f *fakeOCIAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	f.lastArt = art
	f.lastCtx = ctx
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

// stubOCIAdapterFactory substitutes a fixed adapter for whatever
// ociMirrorHandler would otherwise construct dynamically, so cached-path
// tests don't need a real upstream registry. Returns a restore func.
func stubOCIAdapterFactory(t *testing.T, a registry.Adapter) {
	t.Helper()
	orig := ociAdapterFactory
	ociAdapterFactory = func(ecosystem ecosystem.Ecosystem, upstreamHost string) registry.Adapter { return a }
	t.Cleanup(func() { ociAdapterFactory = orig })
}

// ociTestUpstream is a mirror the OCI tests serve on a hostname.
type ociTestUpstream struct {
	ID           string
	TenantID     string
	UpstreamHost string              // the real registry, e.g. "registry-1.docker.io"
	Ecosystem    ecosystem.Ecosystem // "docker" or "helm"
	// Settings are the mirror registry's settings, e.g. its delivery_mode.
	Settings map[string]any
}

// ociTestMirrors holds the mirrors the OCI tests serve, keyed by hostname.
type ociTestMirrors struct {
	byHostname map[string]ociTestUpstream
}

func newOCITestMirrors() *ociTestMirrors {
	return &ociTestMirrors{byHostname: make(map[string]ociTestUpstream)}
}

func newOCITestDeps(t *testing.T) (Deps, *ociTestMirrors, *fakeOCIUsageStore) {
	t.Helper()
	store := memstore.New()
	usageStore := &fakeOCIUsageStore{}
	upstreams := newOCITestMirrors()

	deps := Deps{
		Gateway: cache.New(storagetest.Shared{Store: store}),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                usageStore,
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	return deps, upstreams, usageStore
}

// ociTestHostRouter serves the test mirrors the way the server does: each is a
// mirror registry on its hostname, reached through NewOCIHostHandler as the
// registry hostname listener would hand it over.
func ociTestHostRouter(deps Deps, mirrors *ociTestMirrors) http.Handler {
	handler := NewOCIHostHandler(deps)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		up, ok := mirrors.byHostname[host]
		if !ok {
			http.NotFound(w, r)
			return
		}
		eco := up.Ecosystem
		if eco == "" {
			eco = ecosystem.Docker
		}
		reg := registries.Registry{
			ID: up.ID, TenantID: up.TenantID, Ecosystem: eco, Kind: registries.KindMirror,
			Slug: "mirror", Hostname: host, UpstreamURL: ocimirror.UpstreamScheme(up.UpstreamHost) + "://" + up.UpstreamHost,
			Settings: up.Settings,
		}
		handler.ServeHTTP(w, r.WithContext(registries.NewContext(r.Context(), reg)))
	})
}

func TestOCIHostMirror_BlobCachedOnSecondRequest(t *testing.T) {
	deps, upstreams, usageStore := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)

	do := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("blob-bytes"), nil)
		req.Host = "mirror.test"
		req.Header.Set("Authorization", "Bearer kurra_test")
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

// TestOCIHostMirror_BlobGet_RejectsMalformedDigest is a regression test
// for the path-traversal fix (Finding 7,
// the 2026-09-22 security audit): the blob GET route never
// validated its ref was an actual "sha256:<64 hex>" digest before this
// fix, even though it's documented as "always digest-addressed" — a
// traversal-shaped ref must now be rejected with 400, before ever
// reaching the adapter (so it never becomes part of a storage key).
func TestOCIHostMirror_BlobGet_RejectsMalformedDigest(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)

	cases := []string{
		"evil:..%2f..%2f..%2fetc%2fpasswd",
		"sha256:tooshort",
		"not-a-digest-at-all",
	}
	for _, ref := range cases {
		t.Run(ref, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ref, nil)
			req.Host = "mirror.test"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
	if adapter.calls != 0 {
		t.Fatalf("expected the upstream adapter never to be called, got %d calls", adapter.calls)
	}
}

// TestOCIHostMirror_ManifestGetByDigest_RejectsMalformedDigest is
// TestOCIHostMirror_BlobGet_RejectsMalformedDigest's manifest-route
// sibling — OCIIsDigest only checks for a ":" (the tag grammar's own
// exclusion of it), not that what follows is a well-formed digest, so a
// ":"-containing traversal-shaped ref used to be routed into the
// cacheable digest path unvalidated.
func TestOCIHostMirror_ManifestGetByDigest_RejectsMalformedDigest(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/evil:..%2f..%2f..%2fetc%2fpasswd", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
	}
	if adapter.calls != 0 {
		t.Fatalf("expected the upstream adapter never to be called, got %d calls", adapter.calls)
	}
}

// TestOCIHostMirror_RejectsInvalidRepoNameAndTag covers that the
// repository name and tag must match the distribution-spec grammar before
// either reaches the upstream URL or a storage key.
func TestOCIHostMirror_RejectsInvalidRepoNameAndTag(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	digest := "sha256:" + strings.Repeat("a", 64)
	cases := []struct {
		name, path, code string
	}{
		{"dotdot segment", "/v2/library/../../etc/tags/list", "NAME_INVALID"},
		{"encoded dotdot", "/v2/%2e%2e/%2e%2e/secret/blobs/" + digest, "NAME_INVALID"},
		{"encoded slash", "/v2/library%2F..%2Fx/manifests/latest", "NAME_INVALID"},
		{"dot segment", "/v2/a/./b/tags/list", "NAME_INVALID"},
		{"empty segment", "/v2/a//b/manifests/" + digest, "NAME_INVALID"},
		{"uppercase", "/v2/Library/Alpine/manifests/latest", "NAME_INVALID"},
		{"NUL", "/v2/lib%00rary/tags/list", "NAME_INVALID"},
		{"query injection", "/v2/library%3Fx=1/tags/list", "NAME_INVALID"},
		{"fragment injection", "/v2/library%23x/blobs/" + digest, "NAME_INVALID"},
		{"leading separator", "/v2/-lib/tags/list", "NAME_INVALID"},
		{"over-long name", "/v2/" + strings.Repeat("a", 256) + "/tags/list", "NAME_INVALID"},
		{"dotdot tag", "/v2/library/alpine/manifests/..", "TAG_INVALID"},
		{"traversal tag", "/v2/library/alpine/manifests/..%2F..%2Fx", "TAG_INVALID"},
		{"tag query injection", "/v2/library/alpine/manifests/latest%3Fx=1", "TAG_INVALID"},
		{"tag NUL", "/v2/library/alpine/manifests/latest%00", "TAG_INVALID"},
		{"tag leading dash", "/v2/library/alpine/manifests/-latest", "TAG_INVALID"},
		{"over-long tag", "/v2/library/alpine/manifests/" + strings.Repeat("a", 129), "TAG_INVALID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Host = "mirror.test"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("body = %s, want OCI error code %s", rec.Body.String(), tc.code)
			}
		})
	}
	if adapter.calls != 0 {
		t.Fatalf("expected the upstream adapter never to be called, got %d calls (last %+v)", adapter.calls, adapter.lastArt)
	}

	// Valid edge forms still pass.
	for _, path := range []string{
		"/v2/a/tags/list",
		"/v2/my_org/my__repo/a-b--c.d/manifests/v1.2.3_rc-1",
		"/v2/library/alpine/manifests/" + strings.Repeat("a", 128),
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "mirror.test"
		req.Header.Set("Authorization", "Bearer kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (body: %s)", path, rec.Code, rec.Body.String())
		}
	}
}

// TestOCIHostMirror_ArtifactCarriesUpstreamID checks that the resolved
// mirror registry's ID reaches the served registry.Artifact — cache.Gateway
// needs it to keep two different upstreams' cache entries and credential
// lookups apart (see internal/registry.Artifact.UpstreamID's doc comment).
func TestOCIHostMirror_ArtifactCarriesUpstreamID(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{ID: "up-123", TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("blob-bytes"), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if adapter.lastArt.UpstreamID != "up-123" {
		t.Fatalf("expected UpstreamID %q on the served artifact, got %q", "up-123", adapter.lastArt.UpstreamID)
	}
}

func TestOCIHostMirror_ManifestByDigestCached(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "helm", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["helm-mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "helm", UpstreamHost: "ghcr.io"}

	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/myorg/mychart/manifests/"+ociDigestOf(`{"schemaVersion":2}`), nil)
	req.Host = "helm-mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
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

// TestOCIHostMirror_ManifestByDigestSetsContentTypeFromBody is the fix
// this test guards: serveArtifactWithAdapter's unbuffered io.Copy never
// set Content-Type at all for the cached manifest path, which a real
// docker/OCI client rejects the pull over ("unsupported manifest media
// type"). ociManifestGetHandler now sniffs the manifest's own declared
// mediaType and serves that instead.
func TestOCIHostMirror_ManifestByDigestSetsContentTypeFromBody(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	body := `{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","config":{"mediaType":"application/vnd.docker.container.image.v1+json"}}`
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: body}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	router := ociTestHostRouter(deps, upstreams)
	wantDigest := ociDigestOf(body)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/"+wantDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/vnd.docker.distribution.manifest.v2+json" {
		t.Fatalf("Content-Type = %q, want the manifest's own top-level mediaType (not its nested config's)", ct)
	}
	if digest := rec.Header().Get("Docker-Content-Digest"); digest != wantDigest {
		t.Fatalf("Docker-Content-Digest = %q, want %q", digest, wantDigest)
	}
}

func TestOCIHostMirror_ProbeReachableAtRoot(t *testing.T) {
	// The whole point of hostname dispatch: a real client addresses
	// "<host>/v2/" directly, with no path prefix. UpstreamHost points at
	// an address nothing listens on — the probe must never actually
	// depend on reaching it (see ociMirrorHandler's OCIKindProbe case
	// doc): once kurra's own auth passes, 200 every time, regardless of
	// whether the mirrored upstream is itself reachable right now.
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "127.0.0.1:0"}

	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("probe at /v2/ status = %d, want 200 regardless of upstream reachability", rec.Code)
	}
}

func TestWithOCIAuth_RejectsMissingToken(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
	req.Host = "mirror.test"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestWithOCIAuth_AcceptsBasicWithTokenAsPassword covers docker
// login/helm registry login's actual wire behavior: any username, the
// kurra token as the password — see WithOCIAuth's doc comment.
func TestWithOCIAuth_AcceptsBasicWithTokenAsPassword(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"})
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("blob-bytes"), nil)
	req.Host = "mirror.test"
	req.SetBasicAuth("any-username", "kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "blob-bytes" {
		t.Fatalf("status=%d body=%q, want 200 blob-bytes", rec.Code, rec.Body.String())
	}
}

func TestWithOCIAuth_RejectsInvalidBasicPassword(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
	req.Host = "mirror.test"
	req.SetBasicAuth("x", "not-a-real-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	wa := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wa, `realm="http://mirror.test/v2/token"`) || !strings.Contains(wa, `service="mirror.test"`) {
		t.Fatalf("WWW-Authenticate = %q, want a distribution-spec Bearer challenge", wa)
	}
	if !strings.Contains(wa, `scope="repository:library/alpine:pull"`) {
		t.Fatalf("WWW-Authenticate = %q, want a repository scope for a blob GET", wa)
	}
}

// TestWithOCIAuth_RejectsCrossTenantToken guards the gap the architecture doc
// documents fixing: a valid token for tenant t1 must not authenticate
// against an OCI mirror owned by a different tenant (t2) purely because
// Host-header routing resolved to it.
func TestWithOCIAuth_RejectsCrossTenantToken(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t2", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

// --- ociChallenge -----------------------------------------------------------

func TestOCIChallenge_ProbeAndTokenHaveNoScope(t *testing.T) {
	for _, path := range []string{"/v2/", "/v2/token"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "mirror.test"
		c := newTestContext(httptest.NewRecorder(), req)

		got := ociChallenge(c)
		want := `Bearer realm="http://mirror.test/v2/token",service="mirror.test"`
		if got != want {
			t.Fatalf("ociChallenge(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestOCIChallenge_RepoRequestIncludesScope(t *testing.T) {
	cases := []struct {
		method string
		path   string
		scope  string
	}{
		{http.MethodGet, "/v2/library/alpine/manifests/latest", "repository:library/alpine:pull"},
		{http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "repository:library/alpine:pull"},
		{http.MethodGet, "/v2/library/alpine/tags/list", "repository:library/alpine:pull"},
		{http.MethodPut, "/v2/library/alpine/manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "repository:library/alpine:pull,push"},
		{http.MethodPost, "/v2/library/alpine/blobs/uploads/", "repository:library/alpine:pull,push"},
		{http.MethodPut, "/v2/library/alpine/blobs/uploads/abc", "repository:library/alpine:pull,push"},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Host = "mirror.test"
		gc := newTestContext(httptest.NewRecorder(), req)

		got := ociChallenge(gc)
		want := fmt.Sprintf(`Bearer realm="http://mirror.test/v2/token",service="mirror.test",scope=%q`, c.scope)
		if got != want {
			t.Fatalf("ociChallenge(%s %q) = %q, want %q", c.method, c.path, got, want)
		}
	}
}

// --- OCITokenHandler / the distribution-spec login dance --------------------

func TestOCITokenHandler_EchoesVerifiedTokenAsBearer(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/token", nil)
	req.Host = "mirror.test"
	req.SetBasicAuth("any-username", "kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store on a response carrying a token", cc)
	}
	if !strings.Contains(rec.Body.String(), `"token":"kurra_test"`) || !strings.Contains(rec.Body.String(), `"access_token":"kurra_test"`) {
		t.Fatalf("body = %s, want token/access_token echoing the verified credential", rec.Body.String())
	}
}

func TestOCITokenHandler_RejectsMissingCredential(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/token", nil)
	req.Host = "mirror.test"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if wa := rec.Header().Get("WWW-Authenticate"); strings.Contains(wa, "scope=") {
		t.Fatalf("WWW-Authenticate = %q, want no scope on /v2/token itself", wa)
	}
}

// TestOCIDockerLoginFlow_EndToEnd chains the three requests a real
// distribution-spec client makes: an unauthenticated probe to discover
// the challenge, a token-endpoint exchange using the realm/service it
// found, then a real pull using the returned bearer token — proving the
// whole dance works, not just its pieces in isolation.
func TestOCIDockerLoginFlow_EndToEnd(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"})
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	// 1. Unauthenticated probe — expect a distribution-spec challenge.
	probeReq := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	probeReq.Host = "mirror.test"
	probeRec := httptest.NewRecorder()
	router.ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusUnauthorized {
		t.Fatalf("probe status = %d, want 401", probeRec.Code)
	}
	wa := probeRec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wa, `realm="http://mirror.test/v2/token"`) || !strings.Contains(wa, `service="mirror.test"`) {
		t.Fatalf("probe WWW-Authenticate = %q, want realm+service pointing at /v2/token", wa)
	}

	// 2. Token exchange, using real username + kurra token as Basic.
	tokenReq := httptest.NewRequest(http.MethodGet, "/v2/token", nil)
	tokenReq.Host = "mirror.test"
	tokenReq.SetBasicAuth("kurra", "kurra_test")
	tokenRec := httptest.NewRecorder()
	router.ServeHTTP(tokenRec, tokenReq)
	if tokenRec.Code != http.StatusOK {
		t.Fatalf("token status = %d, want 200, body: %s", tokenRec.Code, tokenRec.Body.String())
	}
	if !strings.Contains(tokenRec.Body.String(), `"access_token":"kurra_test"`) {
		t.Fatalf("token body = %s, want access_token kurra_test", tokenRec.Body.String())
	}

	// 3. Real pull, replaying the returned bearer token.
	pullReq := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/"+ociDigestOf("blob-bytes"), nil)
	pullReq.Host = "mirror.test"
	pullReq.Header.Set("Authorization", "Bearer kurra_test")
	pullRec := httptest.NewRecorder()
	router.ServeHTTP(pullRec, pullReq)
	if pullRec.Code != http.StatusOK || pullRec.Body.String() != "blob-bytes" {
		t.Fatalf("pull status=%d body=%q, want 200 blob-bytes", pullRec.Code, pullRec.Body.String())
	}

	// 4. `docker login` itself re-probes /v2/ with the bearer token right
	// after step 2, purely to confirm the exchange worked — this must
	// succeed even though UpstreamHost above ("registry-1.docker.io", a
	// real registry that 401s its own anonymous /v2/) is never actually
	// contacted for it. Regression test for the real bug this fixed: the
	// probe used to proxy to upstream and relay its unrelated anonymous
	// 401 back as if kurra itself had rejected the already-valid token.
	reprobeReq := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	reprobeReq.Host = "mirror.test"
	reprobeReq.Header.Set("Authorization", "Bearer kurra_test")
	reprobeRec := httptest.NewRecorder()
	router.ServeHTTP(reprobeRec, reprobeReq)
	if reprobeRec.Code != http.StatusOK {
		t.Fatalf("re-probe status = %d, want 200 — see ociMirrorHandler's OCIKindProbe case", reprobeRec.Code)
	}
}

// TestOCILiveProxiedRoutes_RunAuthChallengeAgainstRealUpstream is the
// direct regression test for the bug this fixed: tags/list and
// tag-addressed manifest GET are live-proxied (mutable, never cached),
// and used to relay a bare anonymous request via ociProxyGet. A real
// registry — Docker Hub, GHCR, Quay, registry.k8s.io all confirmed live
// — 401s that anonymous request exactly as it does for a digest-
// addressed one, which made any tag-based `docker pull` fail outright
// against every one of them regardless of how valid the caller's kurra
// token was. ociProxyGetAuthenticated now runs the same
// challenge-response dance registry/oci.Adapter already ran for the
// cached path. Deliberately doesn't call stubOCIAdapterFactory: this
// exercises the real production adapter (ociAdapterFactory) against a
// real HTTP server standing in for upstream, not a test double.
func TestOCILiveProxiedRoutes_RunAuthChallengeAgainstRealUpstream(t *testing.T) {
	// This test's "real upstream" is an httptest.Server on loopback, which
	// exchangeBearerToken's realm safety check (Finding 6,
	// the 2026-09-22 security audit) would otherwise reject exactly
	// like a real attacker-controlled realm redirecting to an internal
	// address — opt out for this controlled, this-test-only double.
	SetAllowPrivateUpstreams(true)
	defer SetAllowPrivateUpstreams(false)

	var upstreamSrv *httptest.Server
	upstreamSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"token":"anon-upstream-token"}`))
		case r.Header.Get("Authorization") != "Bearer anon-upstream-token":
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="test-upstream"`, upstreamSrv.URL+"/token"))
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/v2/library/alpine/tags/list":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"name":"library/alpine","tags":["latest"]}`))
		case r.URL.Path == "/v2/library/alpine/manifests/latest":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", ociDigestOf(`{"schemaVersion":2}`))
			w.Write([]byte(`{"schemaVersion":2}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstreamSrv.Close()

	deps, upstreams, _ := newOCITestDeps(t)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{
		TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(upstreamSrv.URL, "http://"),
	}
	router := ociTestHostRouter(deps, upstreams)

	tagsReq := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list", nil)
	tagsReq.Host = "mirror.test"
	tagsReq.Header.Set("Authorization", "Bearer kurra_test")
	tagsRec := httptest.NewRecorder()
	router.ServeHTTP(tagsRec, tagsReq)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("tags/list status = %d, want 200, body: %s", tagsRec.Code, tagsRec.Body.String())
	}
	if !strings.Contains(tagsRec.Body.String(), `"latest"`) {
		t.Fatalf("tags/list body = %s", tagsRec.Body.String())
	}

	manReq := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	manReq.Host = "mirror.test"
	manReq.Header.Set("Authorization", "Bearer kurra_test")
	manRec := httptest.NewRecorder()
	router.ServeHTTP(manRec, manReq)
	if manRec.Code != http.StatusOK {
		t.Fatalf("tag-addressed manifest status = %d, want 200, body: %s", manRec.Code, manRec.Body.String())
	}
	if digest := manRec.Header().Get("Docker-Content-Digest"); digest != ociDigestOf(`{"schemaVersion":2}`) {
		t.Fatalf("Docker-Content-Digest = %q, want the digest of the manifest bytes", digest)
	}
}

// fakeOCICatalog combines fakeCatalogReader (artifacts_test.go, same
// package) with catalog.Recorder, so one fake can back both Deps.Catalog
// (the admin lookup) and Gateway.Catalog (populate's/PopulateFromBytes's
// own RecordCache) — letting a test drive a real tag-addressed manifest
// fetch through the OCI host handler and then verify the resulting catalog row
// through the real lookupArtifactHandler, not a Gateway-internal
// assertion.
type fakeOCICatalog struct {
	*fakeCatalogReader
}

func newFakeOCICatalog() *fakeOCICatalog {
	return &fakeOCICatalog{fakeCatalogReader: &fakeCatalogReader{records: make(map[string]catalog.Record)}}
}

func (f *fakeOCICatalog) RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256Hex, sha1Hex, sri string) error {
	f.records[art.Ecosystem+"/"+art.Name+"/"+art.Version+"/"+art.Path] = catalog.Record{
		Ecosystem: art.Ecosystem, Name: art.Name, Version: art.Version, Path: art.Path,
		UpstreamID: art.UpstreamID, SizeBytes: sizeBytes, SHA256: sha256Hex, SHA1: sha1Hex, SRI: sri,
	}
	return nil
}

func (f *fakeOCICatalog) RecordAccess(ctx context.Context, storageKey string) error { return nil }

var _ catalog.Recorder = (*fakeOCICatalog)(nil)

// TestOCIProxyGetAuthenticated_BlocklistDeniesBeforeReachingUpstream is
// the enforcement half of the tag-addressed-manifest gap: a tag-
// addressed request relays the upstream response live (see
// ociProxyGetAuthenticated's doc), so it must refuse a blacklisted/
// isolated artifact before ever contacting upstream, not after — there's
// no "after" to refuse from once the body's already gone out. Backs the
// product answer to "does Isolate/Blacklist actually stop a real
// docker/helm pull": for a tag-addressed pull, yes, and only because
// this check runs first.
func TestOCIProxyGetAuthenticated_BlocklistDeniesBeforeReachingUpstream(t *testing.T) {
	var upstreamHits int
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Docker-Content-Digest", "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc")
		w.Write([]byte(`{"schemaVersion":2}`))
	}))
	defer upstreamSrv.Close()

	deps, upstreams, _ := newOCITestDeps(t)
	deps.Blocklist = &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}}
	// Production sets the gateway's blocklist to the same checker.
	deps.Gateway.Blocklist = deps.Blocklist
	upstreams.byHostname["mirror.test"] = ociTestUpstream{
		TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(upstreamSrv.URL, "http://"),
	}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("status = %d, want 451 (body: %s)", rec.Code, rec.Body.String())
	}
	if upstreamHits != 0 {
		t.Fatalf("expected upstream never contacted once Blocklist denied it, got %d hits", upstreamHits)
	}
}

// TestOCIProxyGetAuthenticated_ThreadsOrgIDIntoContext checks that the live
// routes (tags/list, tag-addressed manifest GET) reach the adapter with the
// caller's organization id in the context: netguard.IsSafeHostContext
// (internal/registry/transport.go's dial-time/redirect-time check) uses it to
// consult that organization's private-network allowlist. It captures the
// exact ctx the adapter received and checks netguard.OrgIDFromContext against
// it, a unit-level assertion since fakeOCIAdapter never dials the network.
func TestOCIProxyGetAuthenticated_ThreadsOrgIDIntoContext(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if adapter.lastCtx == nil {
		t.Fatal("the adapter's FetchMetadata was never called")
	}
	if got := netguard.OrgIDFromContext(adapter.lastCtx); got != "org1" {
		t.Fatalf("netguard.OrgIDFromContext(ctx) = %q, want %q — org id wasn't threaded through ociProxyGetAuthenticated", got, "org1")
	}
}

// A repository the name reputation check blocks is refused on the live routes
// as on a blob or digest pull, before the upstream is asked.
func TestOCIProxyGetAuthenticated_ReputationRefusesLiveRoutes(t *testing.T) {
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}
	for _, path := range []string{
		"/v2/library/alpine/manifests/latest",
		"/v2/library/alpine/tags/list",
		"/v2/library/alpine/referrers/" + ociGateBlobDigest,
	} {
		t.Run(path, func(t *testing.T) {
			deps, upstreams, _ := newOCITestDeps(t)
			deps.Gateway.Reputation = fakeReputationChecker{verdict: block}
			adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"schemaVersion":2}`}
			stubOCIAdapterFactory(t, adapter)
			upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = "mirror.test"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			ociTestHostRouter(deps, upstreams).ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
			}
			if adapter.calls != 0 {
				t.Fatalf("the upstream was asked %d times for a blocked repository", adapter.calls)
			}
		})
	}
}

// TestOCIProxyGetAuthenticated_TagAddressedManifestPopulatesCatalog is
// the regression test for the actual bug report this fixes: a Helm
// chart's (or any tag-only-resolved OCI artifact's) package-detail page
// had no Governance section because artifacts/lookup 404ed for it —
// ociProxyGetAuthenticated's tag-resolution branch recorded the tag/
// manifest-tag store rows but never wrote a catalog row at all. Drives a
// real tag-addressed manifest GET through the OCI host handler, then calls the
// real lookupArtifactHandler the console's artifact-detail page actually
// hits, exactly the way a browser would after the pull.
func TestOCIProxyGetAuthenticated_TagAddressedManifestPopulatesCatalog(t *testing.T) {
	manifestBody := `{"schemaVersion":2}`
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/library/alpine/manifests/latest":
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", ociDigestOf(manifestBody))
			w.Write([]byte(manifestBody))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstreamSrv.Close()

	deps, upstreams, _ := newOCITestDeps(t)
	fakeCatalog := newFakeOCICatalog()
	deps.Catalog = fakeCatalog
	deps.Gateway.Catalog = fakeCatalog
	upstreams.byHostname["mirror.test"] = ociTestUpstream{
		TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(upstreamSrv.URL, "http://"),
	}
	router := ociTestHostRouter(deps, upstreams)

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tag-addressed manifest status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	// Same lookup the console's package-detail page (artifact.lookup)
	// issues, addressed at the digest the tag just resolved to — the
	// exact field the frontend's default version-selector picks (see
	// package-detail.tsx's applySelection/manifestPathPrefix).
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?ecosystem=docker&name=library%2Falpine&path=manifests%2Fsha256%3A"+sha256Hex(manifestBody), nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
	lookupArtifactHandler(deps)(c)

	if w.Code != http.StatusOK {
		t.Fatalf("artifacts/lookup status = %d, want 200 (body: %s) — the catalog row this needs was never written", w.Code, w.Body.String())
	}
	wantSHA256 := sha256.Sum256([]byte(manifestBody))
	if got := hex.EncodeToString(wantSHA256[:]); !strings.Contains(w.Body.String(), got) {
		t.Fatalf("artifacts/lookup body = %s, want it to carry sha256 %s of the manifest just fetched", w.Body.String(), got)
	}
}

// --- presigning (blob GET redirect, blob push) -----------------------------

// pushPrincipalDeps builds newOCITestDeps but with a token that resolves
// to a tenancy.RolePublisher principal, so push-gated requests succeed.
// Wires a real PermissionResolver (rbactest's fixture, mirroring the
// seeded system-role catalog) — HasPermission fails closed with no
// resolver, so OCIRequirePush's oci:publish check would otherwise
// deny every push request here regardless of the token's role.
func pushOCITestDeps(t *testing.T) (Deps, *ociTestMirrors) {
	t.Helper()
	deps, upstreams, _ := newOCITestDeps(t)
	deps.Tokens = &fakeOCITokenStore{
		validToken: "kurra_test",
		// RoleID set too — resolvePrincipalPermissions resolves by
		// RoleID, and rbactest's system-role "id" is just
		// the role's name (see its doc).
		principal: auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
	}
	deps.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil)
	deps.PresignTTL = time.Minute
	return deps, upstreams
}

// TestOCI_BlobGet_StreamsByDefault: without a delivery_mode a cached blob
// streams through kurra, even from storage that can presign.
func TestOCI_BlobGet_StreamsByDefault(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	store := storagetest.NewPresignStore()
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewBufferString("blob-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	ociTestHostRouter(deps, upstreams).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "blob-bytes" {
		t.Fatalf("status = %d, body %q; want 200 with the blob", rec.Code, rec.Body.String())
	}
	if n := len(store.Presigns()); n != 0 {
		t.Fatalf("presign calls = %d, want none in proxy mode", n)
	}
}

func TestOCI_BlobGet_RedirectsWhenStoreSupportsPresigning(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	store := storagetest.NewPresignStore()
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io",
		Settings: map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect}}

	// Pre-populate the tenant's bucket directly, bypassing a real upstream
	// fetch — what matters here is the redirect decision, not populate.
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewBufferString("blob-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	router := ociTestHostRouter(deps, upstreams)
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/blobs/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307", rec.Code)
	}
	presigns := store.Presigns()
	if len(presigns) != 1 {
		t.Fatalf("presign calls = %d, want 1", len(presigns))
	}
	if loc, want := rec.Header().Get("Location"), storagetest.URLFor(presigns[0].Key); loc != want {
		t.Fatalf("Location = %q, want %q", loc, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store on a presigned redirect", got)
	}

	// A presigned redirect never streams a byte through kurra, but it
	// still has to count as a cache hit — PresignGet only ever succeeds
	// once the blob is already in storage — or a tenant whose blobs are
	// always presigned (the common case once anything's cached) never
	// shows a hit in usage at all. Regression coverage for that gap.
	usageStore, ok := deps.Usage.(*fakeOCIUsageStore)
	if !ok {
		t.Fatalf("deps.Usage is %T, want *fakeOCIUsageStore", deps.Usage)
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "docker" || !usageStore.hits[0] {
		t.Fatalf("expected exactly one recorded docker cache hit, got calls=%v hits=%v", usageStore.calls, usageStore.hits)
	}
	if !usageStore.redirected[0] {
		t.Fatal("a redirect was metered as bytes served, not bytes redirected")
	}
	if want := int64(len("blob-bytes")); usageStore.sizes[0] != want {
		t.Fatalf("recorded size = %d, want the object's real size %d", usageStore.sizes[0], want)
	}
}

const ociGateBlobDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// ociCachedBlobEnv serves a cached docker blob from a presigning store, so a
// GET would redirect unless something refuses it first.
func ociCachedBlobEnv(t *testing.T) (http.Handler, Deps, *storagetest.PresignStore) {
	t.Helper()
	deps, upstreams := pushOCITestDeps(t)
	store := storagetest.NewPresignStore()
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io",
		Settings: map[string]any{registries.SettingDeliveryMode: registries.DeliveryRedirect}}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/" + ociGateBlobDigest}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewBufferString("blob-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}
	return ociTestHostRouter(deps, upstreams), deps, store
}

func ociBlobRequest(router http.Handler, method string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/v2/library/alpine/blobs/"+ociGateBlobDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// A cached blob is still subject to governance: the redirect mints a URL
// that bypasses kurra, so a blocked artifact must never get one.
func TestOCI_BlobGet_GovernanceRefusesBeforeRedirect(t *testing.T) {
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}
	cases := []struct {
		name   string
		setup  func(deps Deps)
		status int
	}{
		{"reputation block", func(deps Deps) { deps.Gateway.Reputation = fakeReputationChecker{verdict: block} }, http.StatusForbidden},
		{"blocklist block", func(deps Deps) { deps.Gateway.Blocklist = &fakeBlocklistChecker{verdict: block} }, http.StatusUnavailableForLegalReasons},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, deps, store := ociCachedBlobEnv(t)
			tc.setup(deps)

			rec := ociBlobRequest(router, http.MethodGet)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.status, rec.Body.String())
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("a blocked blob was redirected to %q", loc)
			}
			if calls := store.Presigns(); len(calls) != 0 {
				t.Fatalf("presigned %d URLs for a blocked blob", len(calls))
			}
		})
	}
}

// getCountingStore counts reads of object bodies.
type getCountingStore struct {
	*storagetest.PresignStore
	gets int
}

func (s *getCountingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.gets++
	return s.PresignStore.Get(ctx, key)
}

// A HEAD on a cached blob is answered from its metadata: no body is read, no
// URL is minted and nothing goes upstream.
func TestOCI_BlobHead_CachedAnsweredFromStat(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	store := &getCountingStore{PresignStore: storagetest.NewPresignStore()}
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "upstream-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/" + ociGateBlobDigest}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewBufferString("blob-bytes")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	rec := ociBlobRequest(ociTestHostRouter(deps, upstreams), http.MethodHead)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got, want := rec.Header().Get("Content-Length"), fmt.Sprint(len("blob-bytes")); got != want {
		t.Fatalf("Content-Length = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Docker-Content-Digest"); got != ociGateBlobDigest {
		t.Fatalf("Docker-Content-Digest = %q, want %q", got, ociGateBlobDigest)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD returned a body: %q", rec.Body.String())
	}
	if store.gets != 0 {
		t.Fatalf("HEAD read the object body %d times, want 0", store.gets)
	}
	if adapter.calls != 0 || len(store.Presigns()) != 0 {
		t.Fatalf("HEAD went upstream (%d calls) or presigned (%d)", adapter.calls, len(store.Presigns()))
	}
}

func TestOCI_BlobGet_RefusedWhenEcosystemDisabled(t *testing.T) {
	router, deps, store := ociCachedBlobEnv(t)
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"docker"}}}

	rec := ociBlobRequest(router, http.MethodGet)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "" || len(store.Presigns()) != 0 {
		t.Fatalf("a disabled ecosystem's blob was redirected to %q", loc)
	}
}

// A tenant with no storage gets the shared 424, on GET and HEAD alike.
func TestOCI_Blob_NoStorageIs424(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			router, deps, _ := ociCachedBlobEnv(t)
			deps.Gateway.Buckets = storagetest.None{}

			rec := ociBlobRequest(router, method)
			if rec.Code != BucketNotConfiguredStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, BucketNotConfiguredStatus, rec.Body.String())
			}
			if method == http.MethodGet && !strings.Contains(rec.Body.String(), "no storage configured") {
				t.Fatalf("body = %q, want the missing-storage message", rec.Body.String())
			}
		})
	}
}

// TestOCIHostMirror_MirrorRefusesPush covers that a mirror accepts
// no pushes. Every write answers 405 UNSUPPORTED, issues no Location (in
// particular no 307 to a presigned PUT into the mirror's cache key space)
// and writes nothing, even for a principal allowed to push.
func TestOCIHostMirror_MirrorRefusesPush(t *testing.T) {
	deps, upstreams := pushOCITestDeps(t)
	store := storagetest.NewPresignStore()
	deps.Gateway.Buckets = storagetest.Shared{Store: store}
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	router := ociTestHostRouter(deps, upstreams)

	body := "blob-bytes"
	digest := "sha256:" + sha256Hex(body)
	cases := []struct{ method, path string }{
		{http.MethodPost, "/v2/library/alpine/blobs/uploads/"},
		{http.MethodPost, "/v2/library/alpine/blobs/uploads/?digest=" + digest},
		{http.MethodPatch, "/v2/library/alpine/blobs/uploads/upload-1"},
		{http.MethodPut, "/v2/library/alpine/blobs/uploads/upload-1?digest=" + digest},
		{http.MethodGet, "/v2/library/alpine/blobs/uploads/upload-1"},
		{http.MethodDelete, "/v2/library/alpine/blobs/uploads/upload-1"},
		{http.MethodPut, "/v2/library/alpine/manifests/latest"},
		{http.MethodPut, "/v2/library/alpine/manifests/" + digest},
		{http.MethodDelete, "/v2/library/alpine/manifests/" + digest},
		{http.MethodDelete, "/v2/library/alpine/blobs/" + digest},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(body))
			req.Host = "mirror.test"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405 (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"UNSUPPORTED"`) {
				t.Fatalf("body = %s, want OCI error code UNSUPPORTED", rec.Body.String())
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("unexpected Location %q on a refused push", loc)
			}
		})
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("expected nothing written to storage, got %d objects", n)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected no upstream call, got %d", adapter.calls)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (f *fakeOCITokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

func TestOCIHostMirror_HeadManifestAndBlob(t *testing.T) {
	manifest := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json"}`
	manifestDigest, blobDigest := ociDigestOf(manifest), ociDigestOf("blob-bytes")
	cases := []struct {
		name, path, body, wantType, wantDigest string
	}{
		{"manifest by digest", "/v2/library/alpine/manifests/" + manifestDigest, manifest, "application/vnd.oci.image.manifest.v1+json", manifestDigest},
		// The tag route's Content-Type is the manifest's own media type even
		// when the upstream sends none: containerd takes the descriptor type
		// from the HEAD and skips the GET.
		{"manifest by tag", "/v2/library/alpine/manifests/latest", manifest, "application/vnd.oci.image.manifest.v1+json", manifestDigest},
		{"blob", "/v2/library/alpine/blobs/" + blobDigest, "blob-bytes", "application/octet-stream", blobDigest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps, upstreams, _ := newOCITestDeps(t)
			stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: tc.body})
			upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
			router := ociTestHostRouter(deps, upstreams)

			req := httptest.NewRequest(http.MethodHead, tc.path, nil)
			req.Host = "mirror.test"
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if rec.Body.Len() != 0 {
				t.Fatalf("HEAD returned a body: %q", rec.Body.String())
			}
			if got, want := rec.Header().Get("Content-Length"), fmt.Sprint(len(tc.body)); got != want {
				t.Fatalf("Content-Length = %q, want %q", got, want)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.wantType {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantType)
			}
			wantDigest := tc.wantDigest
			if wantDigest == "" {
				sum := sha256.Sum256([]byte(tc.body))
				wantDigest = "sha256:" + hex.EncodeToString(sum[:])
			}
			if got := rec.Header().Get("Docker-Content-Digest"); got != wantDigest {
				t.Fatalf("Docker-Content-Digest = %q, want %q", got, wantDigest)
			}
		})
	}
}
