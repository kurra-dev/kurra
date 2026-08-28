package pypi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/therealgambo/cachegate/internal/registry"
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
	if a.Client != http.DefaultClient {
		t.Fatal("expected New to use http.DefaultClient")
	}
}
