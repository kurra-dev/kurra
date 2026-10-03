package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	mavenreg "github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/usage"
)

func TestMavenParsePath(t *testing.T) {
	cases := []struct {
		path        string
		wantName    string
		wantVersion string
		wantOK      bool
	}{
		{"com/google/code/gson/gson/2.10.1/gson-2.10.1.jar", "com.google.code.gson:gson", "2.10.1", true},
		{"com/google/code/gson/gson/2.10.1/gson-2.10.1.jar.sha1", "com.google.code.gson:gson", "2.10.1", true},
		{"junit/junit/4.13.2/junit-4.13.2.pom", "junit:junit", "4.13.2", true},
		{"too/short.jar", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		name, version, ok := mavenParsePath(c.path)
		if ok != c.wantOK || name != c.wantName || version != c.wantVersion {
			t.Errorf("mavenParsePath(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.path, name, version, ok, c.wantName, c.wantVersion, c.wantOK)
		}
	}
}

func TestMavenIsMetadataPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"com/google/code/gson/gson/maven-metadata.xml", true},
		{"com/google/code/gson/gson/maven-metadata.xml.sha1", true},
		{"com/google/code/gson/gson/maven-metadata.xml.md5", true},
		{"com/google/code/gson/gson/2.10.1/gson-2.10.1.jar", false},
		{"com/google/code/gson/gson/2.10.1/maven-metadata.xml", true}, // per-version snapshot metadata
	}
	for _, c := range cases {
		if got := mavenIsMetadataPath(c.path); got != c.want {
			t.Errorf("mavenIsMetadataPath(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

// fakeUsageStore discards RecordRequest calls; only Recorder is exercised
// by serveArtifact, so TenantUsage is never actually called here.
type fakeUsageStore struct{}

func (fakeUsageStore) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return nil
}
func (fakeUsageStore) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeCredentialStore is a working in-memory credential.Store — mirrors
// internal/cache's own private fakeCredentialStore (cache_test.go),
// which can't be imported cross-package. Shared across this package's
// *_test.go files, same as newTestContext/callHandler/withTestPrincipal
// below.
type fakeCredentialStore struct {
	byKey  map[[3]string]credential.Resolved // tenantID, ecosystem, upstreamID
	nextID int
}

func newFakeCredentialStore() *fakeCredentialStore {
	return &fakeCredentialStore{byKey: make(map[[3]string]credential.Resolved)}
}

// set pre-seeds a resolved credential directly, for tests that don't go
// through SetCredential's request-shaped path.
func (s *fakeCredentialStore) set(tenantID, ecosystem, upstreamID string, resolved credential.Resolved) {
	resolved.TenantID = tenantID
	resolved.Ecosystem = ecosystem
	resolved.UpstreamID = upstreamID
	if resolved.ID == "" {
		s.nextID++
		resolved.ID = fmt.Sprintf("fake-cred-%d", s.nextID)
	}
	s.byKey[[3]string{tenantID, ecosystem, upstreamID}] = resolved
}

func (s *fakeCredentialStore) SetCredential(ctx context.Context, tenantID, ecosystem, upstreamID, scheme, username, secret string) (credential.Credential, error) {
	s.nextID++
	resolved := credential.Resolved{
		Credential: credential.Credential{
			ID: fmt.Sprintf("fake-cred-%d", s.nextID), TenantID: tenantID, Ecosystem: ecosystem,
			UpstreamID: upstreamID, Scheme: scheme, Username: username, CreatedAt: time.Now(),
		},
		Secret: secret,
	}
	s.byKey[[3]string{tenantID, ecosystem, upstreamID}] = resolved
	return resolved.Credential, nil
}

func (s *fakeCredentialStore) GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (credential.Resolved, error) {
	resolved, ok := s.byKey[[3]string{tenantID, ecosystem, upstreamID}]
	if !ok {
		return credential.Resolved{}, credential.ErrNotFound
	}
	return resolved, nil
}

func (s *fakeCredentialStore) ListCredentials(ctx context.Context, tenantID string, filter credential.ListFilter) (credential.CredentialPage, error) {
	var page credential.CredentialPage
	for _, r := range s.byKey {
		if r.TenantID == tenantID {
			page.Records = append(page.Records, r.Credential)
		}
	}
	return page, nil
}

func (s *fakeCredentialStore) DeleteCredential(ctx context.Context, tenantID, id string) error {
	for k, r := range s.byKey {
		if r.TenantID == tenantID && r.ID == id {
			delete(s.byKey, k)
			return nil
		}
	}
	return credential.ErrNotFound
}

// newTestContext builds a *gin.Context for a direct handler-invocation test
// — the standard pattern this package's tests use in place of gin's normal
// engine.ServeHTTP dispatch, matching the request/recorder pair to a
// context without going through real route matching. Shared across this
// package's test files, same as withTestPrincipal below.
func newTestContext(rec *httptest.ResponseRecorder, req *http.Request) *gin.Context {
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	return c
}

// withTestPrincipal attaches a fixed test principal to c, standing in for
// what a with*Auth middleware would have set from a real token.
func withTestPrincipal(c *gin.Context) {
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
}

// withTestMavenMirror is withTestPrincipal for a request that route
// resolution resolved to a Maven mirror registry of tenant t1.
func withTestMavenMirror(c *gin.Context) {
	withTestPrincipal(c)
	c.Set(registryContextKey, registries.Registry{
		ID: "mirror-1", TenantID: "t1", Ecosystem: registries.Maven, Kind: registries.KindMirror, Slug: "maven-central",
	})
}

// callHandler invokes h(c) and then flushes any response gin.Context
// methods (c.Status, c.Redirect, ...) recorded but didn't write out —
// gin only flushes those automatically after a full middleware chain via
// Engine.handleHTTPRequest's post-c.Next() WriteHeaderNow call. Calling a
// handler directly, as these tests do, bypasses that, so tests need to
// flush explicitly instead. WriteHeaderNow is a no-op if a body write
// already flushed the header itself.
func callHandler(c *gin.Context, h func(*gin.Context)) {
	h(c)
	c.Writer.WriteHeaderNow()
}

func TestMavenHandler_MetadataLiveProxied(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Header().Set("Content-Type", "text/xml")
		w.Write([]byte("<metadata/>"))
	}))
	defer upstream.Close()

	adapter := &mavenreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}}
	handler := mavenHandler(deps)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/maven/com/google/code/gson/gson/maven-metadata.xml", nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: "/com/google/code/gson/gson/maven-metadata.xml"}}
		withTestMavenMirror(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, rec.Code)
		}
		if body := rec.Body.String(); body != "<metadata/>" {
			t.Fatalf("request %d: body = %q", i, body)
		}
	}

	if upstreamCalls != 2 {
		t.Fatalf("expected metadata to be live-proxied on every request, got %d upstream calls", upstreamCalls)
	}
}

func TestMavenHandler_ArtifactCachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("jar-bytes"))
	}))
	defer upstream.Close()

	adapter := &mavenreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}}
	handler := mavenHandler(deps)

	const path = "com/google/code/gson/gson/2.10.1/gson-2.10.1.jar"
	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/maven/"+path, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: "/" + path}}
		withTestMavenMirror(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "jar-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}

// TestMavenHandler_UpstreamNotFoundPassthrough pins that an upstream
// 404 on a file is a 404 (Maven/Gradle probe optional files and repos),
// while other upstream failures stay 502.
func TestMavenHandler_UpstreamNotFoundPassthrough(t *testing.T) {
	for _, tc := range []struct{ upstream, want int }{
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusInternalServerError, http.StatusBadGateway},
		{http.StatusForbidden, http.StatusBadGateway},
	} {
		t.Run(http.StatusText(tc.upstream), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.upstream)
			}))
			defer upstream.Close()
			reg := registry.NewManager()
			reg.Register(&mavenreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
			handler := mavenHandler(Deps{Gateway: cache.New(reg, memstore.New()), Usage: fakeUsageStore{}})

			const path = "com/acme/lib/1.0/lib-1.0.jar"
			req := httptest.NewRequest(http.MethodGet, "/maven/"+path, nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{{Key: "path", Value: "/" + path}}
			withTestMavenMirror(c)
			callHandler(c, handler)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestMavenHandler_RejectsPathTraversal(t *testing.T) {
	deps := Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: fakeUsageStore{}}
	handler := mavenHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/maven/../../etc/passwd", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/../../etc/passwd"}}
	withTestMavenMirror(c)
	callHandler(c, handler)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// mavenPathTestRouter serves mavenHandler through a real gin engine (so the
// request path is percent-decoded as in production) against a fake upstream
// that records every path and query it receives.
func mavenPathTestRouter(t *testing.T) (*gin.Engine, *[]string) {
	t.Helper()
	paths := &[]string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.URL.RawQuery != "" {
			p += "?" + r.URL.RawQuery
		}
		*paths = append(*paths, p)
		w.Write([]byte("bytes"))
	}))
	t.Cleanup(upstream.Close)

	adapter := &mavenreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)
	deps := Deps{Registry: reg, Gateway: cache.New(reg, memstore.New()), Usage: fakeUsageStore{}}

	engine := gin.New()
	engine.GET("/maven/*path", func(c *gin.Context) { withTestMavenMirror(c) }, mavenHandler(deps))
	return engine, paths
}

// TestMavenHandler_RejectsUnsafePathSegments covers that decoded
// "?"/"#", control characters, backslashes and empty or dot segments never
// reach the upstream URL or a storage key.
func TestMavenHandler_RejectsUnsafePathSegments(t *testing.T) {
	router, paths := mavenPathTestRouter(t)
	for _, p := range []string{
		"/maven/org/foo/bar/1.0/bar-1.0.jar%3Fx=1",
		"/maven/org/foo/bar/1.0/bar-1.0.jar%23frag",
		"/maven/org/foo%3Fx=1/bar/maven-metadata.xml",
		"/maven/org/foo%23x/bar/maven-metadata.xml",
		"/maven/org/foo/bar/1.0/bar-1.0%00.jar",
		"/maven/org/foo/bar/1.0/bar-1.0%0d%0a.jar",
		"/maven/org/foo%5C..%5Cbar/bar/1.0/bar-1.0.jar",
		"/maven/org/%2e%2e/%2e%2e/etc/passwd/x",
		"/maven/org//bar/1.0/bar-1.0.jar",
		"/maven/org/./bar/1.0/bar-1.0.jar",
		"/maven/org/foo/bar/1.0/bar%201.0.jar",
		"/maven/org/foo/bar/1.0/bar-1.0.jar%3Ca%3E",
	} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
	if len(*paths) != 0 {
		t.Fatalf("expected no upstream request, got %v", *paths)
	}
}

// TestMavenHandler_AllowsDotsInsideSegments checks ".." is only rejected as
// a whole segment, not as a substring of a legitimate version.
func TestMavenHandler_AllowsDotsInsideSegments(t *testing.T) {
	router, paths := mavenPathTestRouter(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/maven/org/foo/bar/1.0..2/bar-1.0..2.jar", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(*paths) != 1 || (*paths)[0] != "/org/foo/bar/1.0..2/bar-1.0..2.jar" {
		t.Fatalf("upstream paths = %v", *paths)
	}
}
