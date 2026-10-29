package npm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestIsPublicUpstream(t *testing.T) {
	for upstream, want := range map[string]bool{
		"":                                true,
		"https://registry.npmjs.org":      true,
		"https://registry.npmjs.org/":     true,
		"https://REGISTRY.npmjs.org":      true,
		"https://npm.mycompany.com":       false,
		"https://registry.npmjs.org.evil": false,
	} {
		if got := IsPublicUpstream(upstream); got != want {
			t.Errorf("IsPublicUpstream(%q) = %v, want %v", upstream, got, want)
		}
	}
}

func TestAdapterFetch_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("tarball-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "tarball-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/left-pad/-/left-pad-1.0.0.tgz"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesBearerAuth(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("tarball-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "bearer", Token: "npm-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if gotAuth != "Bearer npm-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "does-not-exist", Path: "x.tgz"}); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("ETag", `"abc123"`)
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("Age", "7")
		w.Write([]byte(`{"name":"left-pad"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "left-pad"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"name":"left-pad"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	if res.CacheControl != "public, max-age=300" || res.Age != "7" {
		t.Fatalf("caching headers = %q, Age %q", res.CacheControl, res.Age)
	}
	if res.NotModified {
		t.Fatal("NotModified should be false for a fresh 200")
	}
	if gotPath != "/left-pad" {
		t.Fatalf("upstream path = %q, want /left-pad", gotPath)
	}
}

func TestAdapterFetchMetadata_AttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotAuth, gotIfNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "left-pad"},
		&registry.Credential{Scheme: "bearer", Token: "npm-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if gotAuth != "Bearer npm-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if gotIfNoneMatch != `"abc123"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"abc123"`)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
	if len(res.Body) != 0 {
		t.Fatalf("expected no body on a 304, got %q", res.Body)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not found"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "does-not-exist"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
	if string(res.Body) != `{"error":"not found"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestAdapterFetchVersionManifest_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"name":"left-pad","version":"1.3.0","license":"WTFPL"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchVersionManifest(context.Background(), nil, "left-pad", "1.3.0")
	if err != nil {
		t.Fatalf("FetchVersionManifest: %v", err)
	}
	if gotPath != "/left-pad/1.3.0" {
		t.Fatalf("unexpected request path: %q", gotPath)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"name":"left-pad","version":"1.3.0","license":"WTFPL"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestAdapterFetchVersionManifest_ScopedPackagePath(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	if _, err := a.FetchVersionManifest(context.Background(), nil, "@babel/core", "1.2.3"); err != nil {
		t.Fatalf("FetchVersionManifest: %v", err)
	}
	if gotPath != "/@babel/core/1.2.3" {
		t.Fatalf("unexpected scoped-package request path: %q", gotPath)
	}
}

func TestAdapterFetchVersionManifest_AttachesCredential(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	_, err := a.FetchVersionManifest(context.Background(), &registry.Credential{Scheme: "bearer", Token: "npm-token"}, "left-pad", "1.3.0")
	if err != nil {
		t.Fatalf("FetchVersionManifest: %v", err)
	}
	if gotAuth != "Bearer npm-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
}

func TestAdapterFetchVersionManifest_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"version not found"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchVersionManifest(context.Background(), nil, "left-pad", "999.0.0")
	if err != nil {
		t.Fatalf("FetchVersionManifest: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
	if string(res.Body) != `{"error":"version not found"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestAdapterFetchSecurityJSON_OK(t *testing.T) {
	var gotPath, gotMethod, gotContentType string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotContentType = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"lodash":[{"id":1106900}]}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	reqBody := []byte(`{"lodash":["4.17.4"]}`)
	res, err := a.FetchSecurityJSON(context.Background(), nil, "advisories/bulk", reqBody)
	if err != nil {
		t.Fatalf("FetchSecurityJSON: %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if want := "/-/npm/v1/security/advisories/bulk"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if gotContentType != "application/json" {
		t.Fatalf("outbound Content-Type = %q, want application/json", gotContentType)
	}
	if string(gotBody) != string(reqBody) {
		t.Fatalf("upstream received body %q, want %q", gotBody, reqBody)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"lodash":[{"id":1106900}]}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestAdapterFetchSecurityJSON_AttachesCredential(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	_, err := a.FetchSecurityJSON(context.Background(), &registry.Credential{Scheme: "bearer", Token: "npm-token"}, "audits/quick", []byte(`{}`))
	if err != nil {
		t.Fatalf("FetchSecurityJSON: %v", err)
	}
	if gotAuth != "Bearer npm-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
}

func TestAdapterFetchSecurityJSON_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"bad request"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchSecurityJSON(context.Background(), nil, "advisories/bulk", []byte(`{}`))
	if err != nil {
		t.Fatalf("FetchSecurityJSON: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("StatusCode = %d, want 400", res.StatusCode)
	}
	if string(res.Body) != `{"error":"bad request"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestAdapter_UpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://registry.npmjs.org", "registry.npmjs.org"},
		{"https://npm.mycompany.com:8443", "npm.mycompany.com:8443"},
		{"not a url", "not a url"}, // defensive fallback — see UpstreamHost's doc comment
	}
	for _, tc := range cases {
		a := &Adapter{Upstream: tc.upstream}
		if got := a.UpstreamHost(); got != tc.want {
			t.Errorf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}
}

func TestNewForUpstream(t *testing.T) {
	a := NewForUpstream("https://npm.example.com/", nil)
	if a.Upstream != "https://npm.example.com" {
		t.Fatalf("Upstream = %q, want the trailing slash trimmed", a.Upstream)
	}
	if a.Client != http.DefaultClient {
		t.Fatal("a nil client falls back to http.DefaultClient")
	}
	if a.UpstreamHost() != "npm.example.com" {
		t.Fatalf("UpstreamHost = %q", a.UpstreamHost())
	}
	custom := &http.Client{}
	if NewForUpstream("https://x", custom).Client != custom {
		t.Fatal("the given client is used")
	}
}

func TestAdapterFetchMetadata_VersionAsksForOneVersion(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "@acme/widget", Version: "1.2.3"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/@acme/widget/1.2.3" {
		t.Fatalf("upstream path = %q, want /@acme/widget/1.2.3", gotPath)
	}
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "@acme/widget"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/@acme/widget" {
		t.Fatalf("upstream path = %q, want /@acme/widget", gotPath)
	}
}

func TestName(t *testing.T) {
	if (&Adapter{}).Name() != "npm" {
		t.Fatal(`expected ecosystem name "npm"`)
	}
}

func TestNew(t *testing.T) {
	a := New()
	if a.Upstream != defaultUpstream {
		t.Fatalf("expected default upstream %q, got %q", defaultUpstream, a.Upstream)
	}
	if a.Client != http.DefaultClient {
		t.Fatal("expected New to use http.DefaultClient")
	}
}

func TestAdapterExists(t *testing.T) {
	var gotRawPath, gotAccept, gotAuth string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawPath, gotAccept, gotAuth = r.URL.EscapedPath(), r.Header.Get("Accept"), r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"name":"x"}`))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "tok"}

	for _, tc := range []struct {
		status    int
		wantFound bool
		wantErr   bool
	}{
		{http.StatusOK, true, false},
		{http.StatusNotFound, false, false},
		{http.StatusInternalServerError, false, true},
		{http.StatusTooManyRequests, false, true},
		{http.StatusForbidden, false, true},
	} {
		status = tc.status
		found, err := a.Exists(context.Background(), registry.Artifact{Name: "@acme/widget"}, cred)
		if found != tc.wantFound || (err != nil) != tc.wantErr {
			t.Fatalf("status %d: found=%v err=%v", tc.status, found, err)
		}
		if tc.wantErr {
			var st *registry.ErrUpstreamStatus
			if !errors.As(err, &st) || st.StatusCode != tc.status {
				t.Fatalf("status %d: err = %v, want ErrUpstreamStatus", tc.status, err)
			}
		}
	}
	if gotRawPath != "/@acme%2fwidget" {
		t.Errorf("path = %q, want a scoped name escaped as @scope%%2fname", gotRawPath)
	}
	if gotAccept != "application/vnd.npm.install-v1+json" {
		t.Errorf("Accept = %q, want the abbreviated packument", gotAccept)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q", gotAuth)
	}
}

// An unsafe name, version or file is refused by the adapter itself, before
// any request (and so before any credential) leaves.
func TestAdapter_RefusesUnsafePaths(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "s"}
	ctx := context.Background()

	for _, bad := range []string{"-/../x", "a?b", "a#b", `a\b`, "a/%2e%2e/b", "a//b", "a\nb", "a b", ""} {
		if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: bad}, cred, ""); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("FetchMetadata(name %q) = %v, want ErrUnsafePath", bad, err)
		}
		if bad != "" { // an empty version asks for the whole packument
			if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: "lodash", Version: bad}, cred, ""); !errors.Is(err, ErrUnsafePath) {
				t.Errorf("FetchMetadata(version %q) = %v, want ErrUnsafePath", bad, err)
			}
		}
		if _, err := a.FetchVersionManifest(ctx, cred, "lodash", bad); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("FetchVersionManifest(version %q) = %v, want ErrUnsafePath", bad, err)
		}
		if _, err := a.FetchWithCredential(ctx, registry.Artifact{Name: "lodash", Path: bad}, *cred); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Fetch(path %q) = %v, want ErrUnsafePath", bad, err)
		}
		if _, err := a.Exists(ctx, registry.Artifact{Name: bad}, cred); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Exists(name %q) = %v, want ErrUnsafePath", bad, err)
		}
	}
	if hits != 0 {
		t.Fatalf("upstream was contacted %d times", hits)
	}
}

func TestAdapterExists_UnreachableUpstream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	if _, err := NewForUpstream(url, nil).Exists(context.Background(), registry.Artifact{Name: "x"}, nil); err == nil {
		t.Fatal("a refused connection is an error, not a not-found")
	}
}
