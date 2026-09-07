package nuget

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("nupkg-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "nuget", Name: "newtonsoft.json", Version: "13.0.3", Path: "13.0.3/newtonsoft.json.13.0.3.nupkg"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "nupkg-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("nupkg-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "nuget", Name: "newtonsoft.json", Version: "13.0.3", Path: "13.0.3/newtonsoft.json.13.0.3.nupkg"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "az", Password: "nuget-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "az" || gotPass != "nuget-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "does-not-exist", Path: "x.nupkg"}); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_VersionList(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte(`{"versions":["13.0.3"]}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "Newtonsoft.Json"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"versions":["13.0.3"]}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	// Lowercased per the flat-container protocol, even though Name was
	// passed in mixed case — matches nugetPackageHandler's own convention.
	if want := "/newtonsoft.json/index.json"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_ServiceIndex(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"resources":[]}`))
	}))
	defer srv.Close()

	// An empty Name selects the service index, not a per-package
	// version list — see FetchMetadata's doc.
	a := &Adapter{IndexUpstream: srv.URL + "/v3/index.json", Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "v3/index.json"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if string(res.Body) != `{"resources":[]}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if gotPath != "/v3/index.json" {
		t.Fatalf("upstream path = %q, want /v3/index.json", gotPath)
	}
}

func TestAdapterFetchMetadata_AttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotUser, gotPass, gotIfNoneMatch string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "newtonsoft.json"},
		&registry.Credential{Scheme: "basic", Username: "az", Password: "nuget-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "az" || gotPass != "nuget-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
	if gotIfNoneMatch != `"abc123"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"abc123"`)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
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
}

func TestName(t *testing.T) {
	if (&Adapter{}).Name() != "nuget" {
		t.Fatal(`expected ecosystem name "nuget"`)
	}
}

func TestNew(t *testing.T) {
	a := New()
	if a.Upstream != defaultUpstream {
		t.Fatalf("expected default upstream %q, got %q", defaultUpstream, a.Upstream)
	}
	if a.IndexUpstream != defaultIndexUpstream {
		t.Fatalf("expected default index upstream %q, got %q", defaultIndexUpstream, a.IndexUpstream)
	}
	if a.Client != http.DefaultClient {
		t.Fatal("expected New to use http.DefaultClient")
	}
}
