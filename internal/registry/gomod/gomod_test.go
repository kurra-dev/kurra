package gomod

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterFetch_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/github.com/pkg/errors/@v/v0.9.1.zip" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte("zip-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/pkg/errors", Version: "v0.9.1", Path: "zip"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer rc.Close()

	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "zip-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
}

func TestAdapterFetch_EscapedModulePathPassedThrough(t *testing.T) {
	// Uppercase letters in a module path arrive from the go tool already
	// escaped ("!"+lowercase) — the adapter must not re-escape them.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/github.com/!azure/azure-sdk-for-go/@v/v1.0.0.info" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte(`{"Version":"v1.0.0"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/!azure/azure-sdk-for-go", Version: "v1.0.0", Path: "info"}
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("zip-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/pkg/errors", Version: "v0.9.1", Path: "zip"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "ci", Password: "gomod-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "ci" || gotPass != "gomod-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Name: "does-not-exist", Version: "v0.0.0", Path: "mod"}
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte(`{"Version":"v0.9.1"}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/pkg/errors", Path: "@latest"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"Version":"v0.9.1"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ContentType != "application/json" {
		t.Fatalf("ContentType = %q, want application/json", res.ContentType)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	if want := "/github.com/pkg/errors/@latest"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_VList(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("v0.8.0\nv0.9.0\nv0.9.1\n"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/pkg/errors", Path: "@v/list"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if string(res.Body) != "v0.8.0\nv0.9.0\nv0.9.1\n" {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if want := "/github.com/pkg/errors/@v/list"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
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
	art := registry.Artifact{Ecosystem: "go", Name: "github.com/pkg/errors", Path: "@latest"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "ci", Password: "gomod-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "ci" || gotPass != "gomod-token" {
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
	art := registry.Artifact{Ecosystem: "go", Name: "does-not-exist", Path: "@latest"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestName(t *testing.T) {
	if (&Adapter{}).Name() != "go" {
		t.Fatal(`expected ecosystem name "go"`)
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

// TestAdapterFetch_EscapesVersionInURL covers that a .info version is
// any valid file name, which may contain "#" or "%", so the upstream URL
// must be built escaped rather than with Sprintf.
func TestAdapterFetch_EscapesVersionInURL(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	for _, tc := range []struct{ version, wantPath string }{
		{"v1#x%2fy", "/github.com/foo/bar/@v/v1#x%2fy.info"},
		{"v1#x%2Fy", "/github.com/foo/bar/@v/v1#x%2!fy.info"},
	} {
		art := registry.Artifact{Ecosystem: "go", Name: "github.com/foo/bar", Version: tc.version, Path: "info"}
		rc, err := a.Fetch(context.Background(), art)
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		rc.Close()
		if gotPath != tc.wantPath || gotQuery != "" {
			t.Fatalf("version %q: upstream path = %q query = %q, want %q", tc.version, gotPath, gotQuery, tc.wantPath)
		}
	}
}

// A module's own spelling is written in the wire spelling on every upstream
// request; an already-escaped one is not escaped twice.
func TestAdapter_WritesTheWireSpelling(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	ctx := context.Background()

	for _, name := range []string{"github.com/Azure/x", "github.com/!azure/x"} {
		rc, err := a.Fetch(ctx, registry.Artifact{Name: name, Version: "v1.0.0-RC1", Path: "mod"})
		if err != nil {
			t.Fatal(err)
		}
		rc.Close()
		if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: name, Path: "@latest"}, nil, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: name, Path: "@v/Master.info"}, nil, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Exists(ctx, registry.Artifact{Name: name}, nil); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"/github.com/!azure/x/@v/v1.0.0-!r!c1.mod",
		"/github.com/!azure/x/@latest",
		"/github.com/!azure/x/@v/!master.info",
		"/github.com/!azure/x/@v/list",
	}
	want = append(want, want...)
	if !slices.Equal(paths, want) {
		t.Fatalf("upstream paths = %q, want %q", paths, want)
	}
}

func TestObjectKey_IsTheEscapedCacheKey(t *testing.T) {
	got := ObjectKey("reg1", "github.com/Azure/x", "v1.0.0-RC1", "zip")
	want := registry.Artifact{Ecosystem: "go", RegistryID: "reg1", Name: "github.com/!azure/x", Version: "v1.0.0-!r!c1", Path: "zip"}.CacheKey()
	if got != want {
		t.Fatalf("ObjectKey = %q, want %q", got, want)
	}
	if got == ObjectKey("reg1", "github.com/azure/x", "v1.0.0-RC1", "zip") {
		t.Fatal("modules that differ in case share an object key")
	}
	if got != ObjectKey("reg1", "github.com/!azure/x", "v1.0.0-!r!c1", "zip") {
		t.Fatal("the escaped spelling must give the same key")
	}
}
