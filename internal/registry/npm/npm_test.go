package npm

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
