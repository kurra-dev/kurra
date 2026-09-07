package pypi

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
		w.Write([]byte("wheel-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Version: "2.31.0", Path: "packages/aa/requests-2.31.0.whl"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "wheel-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/packages/aa/requests-2.31.0.whl"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("wheel-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Version: "2.31.0", Path: "packages/aa/requests-2.31.0.whl"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "__token__", Password: "pypi-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "__token__" || gotPass != "pypi-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	if _, err := a.Fetch(context.Background(), registry.Artifact{Path: "does-not-exist.whl"}); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte(`{"name":"requests"}`))
	}))
	defer srv.Close()

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "requests"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"name":"requests"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ContentType != "application/vnd.pypi.simple.v1+json" {
		t.Fatalf("ContentType = %q, want application/vnd.pypi.simple.v1+json", res.ContentType)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	if gotPath != "/simple/requests/" {
		t.Fatalf("upstream path = %q, want /simple/requests/", gotPath)
	}
	if gotAccept != "application/vnd.pypi.simple.v1+json" {
		t.Fatalf("Accept header = %q, want the PEP 691 JSON media type", gotAccept)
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

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "requests"},
		&registry.Credential{Scheme: "basic", Username: "__token__", Password: "pypi-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "__token__" || gotPass != "pypi-token" {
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
		w.Write([]byte(`not found`))
	}))
	defer srv.Close()

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "does-not-exist"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if (&Adapter{}).Name() != "pypi" {
		t.Fatal(`expected ecosystem name "pypi"`)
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
