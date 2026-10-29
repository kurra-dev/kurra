package apt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_PoolFile(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("deb-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{
		Ecosystem: "apt",
		Name:      "bash",
		Version:   "5.2.15-2+b2",
		Path:      "pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "deb-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb"; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetch_ByHash(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("packages-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	path := "dists/bookworm/main/binary-amd64/by-hash/SHA256/deadbeef"
	art := registry.Artifact{Ecosystem: "apt", Path: path}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "packages-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/" + path; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("deb-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "apt", Path: "pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "deploy", Password: "vendor-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "deploy" || gotPass != "vendor-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamNotFound(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "apt", Path: "pool/main/m/missing/missing_1.0_amd64.deb"}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 404 upstream response")
	}
}

func TestAdapterFetchMetadata_Release(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("ETag", `"rel-abc"`)
		w.Write([]byte("Suite: bookworm\nSHA256:\n ..."))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	path := "dists/bookworm/InRelease"
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "apt", Path: path}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != "Suite: bookworm\nSHA256:\n ..." {
		t.Fatalf("unexpected body: %q — Release/InRelease bytes must pass through unmodified", res.Body)
	}
	if res.ETag != `"rel-abc"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"rel-abc"`)
	}
	if want := "/" + path; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_PackagesAttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotUser, gotPass, gotIfNoneMatch string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "apt", Path: "dists/bookworm/main/binary-amd64/Packages"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "deploy", Password: "vendor-token"}, `"pkgs-abc"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "deploy" || gotPass != "vendor-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
	if gotIfNoneMatch != `"pkgs-abc"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"pkgs-abc"`)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
}

// A Release and the indexes it lists are revalidated on every request, so a
// client never gets copies fetched at different times; a by-hash file names
// its own content and may be reused.
func TestAdapterFetchMetadata_RevalidatesAllButByHash(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=120")
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write([]byte("x"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	for path, want := range map[string]bool{
		"dists/bookworm/InRelease":                             true,
		"dists/bookworm/Release.gpg":                           true,
		"dists/bookworm/main/binary-amd64/Packages.xz":         true,
		"dists/bookworm/main/binary-amd64/by-hash/SHA256/ab12": false,
	} {
		for _, etag := range []string{"", `"e"`} {
			res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "apt", Path: path}, nil, etag)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if res.RevalidateEveryRequest != want || res.CacheControl != "max-age=120" {
				t.Fatalf("%s (etag %q): RevalidateEveryRequest = %v, CacheControl %q; want %v", path, etag, res.RevalidateEveryRequest, res.CacheControl, want)
			}
		}
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "apt", Path: "dists/nonexistent-suite/InRelease"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if got := New("https://deb.debian.org/debian").Name(); got != "apt" {
		t.Fatalf("Name() = %q, want %q", got, "apt")
	}
}

func TestUpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://deb.debian.org/debian", "deb.debian.org"},
		{"https://download.docker.com/linux/ubuntu", "download.docker.com"},
		{"not-a-url", "not-a-url"}, // malformed input degrades to the raw string, not a panic
	}
	for _, tc := range cases {
		if got := New(tc.upstream).UpstreamHost(); got != tc.want {
			t.Fatalf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}
}
