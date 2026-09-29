package composer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_DistDownload(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("zip-bytes"))
	}))
	defer upstream.Close()

	// Fetch never consults a.Upstream — art.Path is the whole already-
	// decoded dist URL, exactly as internal/registry/terraform.Adapter.Fetch
	// treats its own art.Path. Bound here to a deliberately different host
	// than the metadata Upstream to prove that.
	a := New("https://repo.packagist.org")
	a.Client = upstream.Client()
	art := registry.Artifact{
		Ecosystem: "composer",
		Name:      "vendor/pkg",
		Version:   "1.0.0",
		Path:      upstream.URL + "/archive/v1.0.0.zip",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "zip-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/archive/v1.0.0.zip"; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetch_UpstreamNotFound(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := New("https://repo.packagist.org")
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "composer", Path: upstream.URL + "/missing.zip"}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 404 upstream response")
	}
}

func TestAdapterFetchMetadata_PackagesJSON(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"pkgs-abc"`)
		w.Write([]byte(`{"packages":[]}`))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "packages.json"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"packages":[]}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ETag != `"pkgs-abc"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"pkgs-abc"`)
	}
	if want := "/packages.json"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_P2AttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotUser, gotPass, gotIfNoneMatch, gotPath string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNotModified)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "composer", Path: "p2/vendor/pkg.json"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "deploy", Password: "vendor-token"}, `"p2-abc"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "deploy" || gotPass != "vendor-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
	if gotIfNoneMatch != `"p2-abc"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"p2-abc"`)
	}
	if want := "/p2/vendor/pkg.json"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "composer", Path: "p2/vendor/nonexistent.json"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if got := New("https://repo.packagist.org").Name(); got != "composer" {
		t.Fatalf("Name() = %q, want %q", got, "composer")
	}
}

func TestUpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://repo.packagist.org", "repo.packagist.org"},
		{"https://satis.example.com/repo", "satis.example.com"},
		{"not-a-url", "not-a-url"}, // malformed input degrades to the raw string, not a panic
	}
	for _, tc := range cases {
		if got := New(tc.upstream).UpstreamHost(); got != tc.want {
			t.Fatalf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}
}
