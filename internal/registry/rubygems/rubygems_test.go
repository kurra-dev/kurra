package rubygems

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_GemFile(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("gem-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "rubygems", Name: "nokogiri", Version: "1.15.0", Path: "nokogiri-1.15.0-x86_64-linux.gem"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "gem-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/gems/nokogiri-1.15.0-x86_64-linux.gem"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesRawAuth(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("gem-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "rubygems", Path: "nokogiri-1.15.0.gem"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "raw", Token: "rubygems_abc123"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if gotAuth != "rubygems_abc123" {
		t.Fatalf("Authorization header = %q, want %q (raw, unprefixed)", gotAuth, "rubygems_abc123")
	}
}

func TestAdapterFetch_UpstreamNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "rubygems", Path: "missing-1.0.0.gem"}
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 404 upstream response")
	}
}

func TestAdapterFetchMetadata_Versions(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("ETag", `"versions-abc"`)
		w.Write([]byte("created_at: 2026-01-01\n---\nnokogiri 1.15.0 abcdef\n"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "rubygems", Path: "versions"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != "created_at: 2026-01-01\n---\nnokogiri 1.15.0 abcdef\n" {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if want := "/versions"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_InfoAttachesConditionalHeader(t *testing.T) {
	var gotPath, gotIfNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "rubygems", Name: "nokogiri", Path: "info/nokogiri"}, nil, `"info-abc"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if gotIfNoneMatch != `"info-abc"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"info-abc"`)
	}
	if want := "/info/nokogiri"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "rubygems", Path: "info/nonexistent"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if got := New().Name(); got != "rubygems" {
		t.Fatalf("Name() = %q, want %q", got, "rubygems")
	}
}

func TestUpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://rubygems.org", "rubygems.org"},
		{"https://gems.example.com", "gems.example.com"},
		{"not-a-url", "not-a-url"}, // malformed input degrades to the raw string, not a panic
	}
	for _, tc := range cases {
		a := &Adapter{Upstream: tc.upstream}
		if got := a.UpstreamHost(); got != tc.want {
			t.Fatalf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}
}
