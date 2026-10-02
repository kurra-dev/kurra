package maven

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
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("jar-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "maven",
		Name:      "com.google.code.gson:gson",
		Version:   "2.10.1",
		Path:      "com/google/code/gson/gson/2.10.1/gson-2.10.1.jar",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "jar-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/com/google/code/gson/gson/2.10.1/gson-2.10.1.jar"; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("jar-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "maven", Name: "com.google.code.gson:gson", Version: "2.10.1", Path: "gson-2.10.1.jar"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "deploy", Password: "maven-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "deploy" || gotPass != "maven-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamNotFound(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "maven",
		Name:      "com.example:missing",
		Version:   "1.0.0",
		Path:      "com/example/missing/1.0.0/missing-1.0.0.jar",
	}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 404 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/xml")
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte("<metadata/>"))
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	path := "com/google/code/gson/gson/maven-metadata.xml"
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "maven", Path: path}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != "<metadata/>" {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ContentType != "text/xml" {
		t.Fatalf("ContentType = %q, want text/xml", res.ContentType)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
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

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "maven", Path: "com/google/code/gson/gson/maven-metadata.xml"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "deploy", Password: "maven-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "deploy" || gotPass != "maven-token" {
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
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "maven", Path: "com/example/missing/maven-metadata.xml"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if got := New().Name(); got != "maven" {
		t.Fatalf("Name() = %q, want %q", got, "maven")
	}
}

// TestAdapterFetch_EscapesPathInURL covers UP-MVN-09: the upstream URL is
// built escaped, so a reserved character in art.Path stays in the path.
func TestAdapterFetch_EscapesPathInURL(t *testing.T) {
	var gotPath, gotQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		w.Write([]byte("jar-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	for _, fetch := range []func(art registry.Artifact) error{
		func(art registry.Artifact) error {
			rc, err := a.Fetch(context.Background(), art)
			if err == nil {
				rc.Close()
			}
			return err
		},
		func(art registry.Artifact) error {
			_, err := a.FetchMetadata(context.Background(), art, nil, "")
			return err
		},
	} {
		gotPath, gotQuery = "", ""
		if err := fetch(registry.Artifact{Ecosystem: "maven", Path: "org/foo/bar/1.0/bar-1.0.jar?x=1#y"}); err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if gotPath != "/org/foo/bar/1.0/bar-1.0.jar?x=1#y" || gotQuery != "" {
			t.Fatalf("upstream path = %q query = %q, want the path passed through literally", gotPath, gotQuery)
		}
	}
}
