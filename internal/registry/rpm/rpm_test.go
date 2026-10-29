package rpm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_PackageFile(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("rpm-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{
		Ecosystem: "rpm",
		Name:      "bash",
		Version:   "5.2.15-1.fc38",
		Path:      "Packages/b/bash-5.2.15-1.fc38.x86_64.rpm",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "rpm-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/Packages/b/bash-5.2.15-1.fc38.x86_64.rpm"; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetch_RepodataFile(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("primary-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	path := "repodata/deadbeef-primary.xml.gz"
	art := registry.Artifact{Ecosystem: "rpm", Path: path}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "primary-bytes" {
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
		w.Write([]byte("rpm-bytes"))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "rpm", Path: "Packages/b/bash-5.2.15-1.fc38.x86_64.rpm"}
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
	art := registry.Artifact{Ecosystem: "rpm", Path: "Packages/m/missing-1.0-1.fc38.x86_64.rpm"}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 404 upstream response")
	}
}

func TestAdapterFetchMetadata_Repomd(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/xml")
		w.Header().Set("ETag", `"repomd-abc"`)
		w.Write([]byte(`<?xml version="1.0"?><repomd></repomd>`))
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	path := "repodata/repomd.xml"
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "rpm", Path: path}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `<?xml version="1.0"?><repomd></repomd>` {
		t.Fatalf("unexpected body: %q — repomd.xml bytes must pass through unmodified", res.Body)
	}
	if res.ETag != `"repomd-abc"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"repomd-abc"`)
	}
	// repomd.xml, its signature and the files it lists must match.
	if !res.RevalidateEveryRequest {
		t.Fatal("repomd.xml may be reused without revalidation")
	}
	if want := "/" + path; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_AttachesCredentialAndConditionalHeader(t *testing.T) {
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
	art := registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "deploy", Password: "vendor-token"}, `"repomd-abc"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "deploy" || gotPass != "vendor-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
	if gotIfNoneMatch != `"repomd-abc"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"repomd-abc"`)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified || !res.RevalidateEveryRequest {
		t.Fatalf("expected a NotModified result to revalidate every request, got %+v", res)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := New(upstream.URL)
	a.Client = upstream.Client()
	art := registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if got := New("https://download.fedoraproject.org/pub/epel/9/Everything/x86_64").Name(); got != "rpm" {
		t.Fatalf("Name() = %q, want %q", got, "rpm")
	}
}

func TestUpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://download.fedoraproject.org/pub/epel/9/Everything/x86_64", "download.fedoraproject.org"},
		{"https://vendor.example.com/rpm-repo", "vendor.example.com"},
		{"not-a-url", "not-a-url"}, // malformed input degrades to the raw string, not a panic
	}
	for _, tc := range cases {
		if got := New(tc.upstream).UpstreamHost(); got != tc.want {
			t.Fatalf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}
}
