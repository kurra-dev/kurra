package oci

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/therealgambo/cachegate/internal/registry"
)

// testHost strips the scheme off an httptest.Server URL so it can stand
// in for a configured mirror's Upstream host.
func testHost(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	host, ok := strings.CutPrefix(srv.URL, "http://")
	if !ok {
		t.Fatalf("unexpected httptest URL %q", srv.URL)
	}
	return host
}

func TestAdapterFetch_Blob(t *testing.T) {
	var gotPath, gotAccept string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      "library/alpine",
		Path:      "blobs/sha256:aaaa",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "blob-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/v2/library/alpine/blobs/sha256:aaaa"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	// Blob requests shouldn't force a manifest Accept header.
	if gotAccept != "" {
		t.Fatalf("unexpected Accept header on a blob request: %q", gotAccept)
	}
}

func TestAdapterFetch_ManifestByDigest(t *testing.T) {
	var gotPath, gotAccept string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Write([]byte(`{"schemaVersion":2}`))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "helm", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "helm",
		Name:      "myorg/mychart",
		Path:      "manifests/sha256:bbbb",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != `{"schemaVersion":2}` {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/v2/myorg/mychart/manifests/sha256:bbbb"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if gotAccept == "" {
		t.Fatal("expected a manifest Accept header to be set")
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "robot", Password: "docker-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "robot" || gotPass != "docker-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

func TestAdapterFetch_UpstreamUnauthorized(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://auth.example/token",service="example"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      "library/alpine",
		Path:      "manifests/latest",
	}

	// This is the expected, documented gap: Fetch is anonymous-only, so a
	// registry that requires the challenge-response flow (Docker Hub,
	// private repos) surfaces as an error here rather than being handled.
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 401 upstream response")
	}
}

func TestNew_Name(t *testing.T) {
	a := New("dockerhub-mirror", "registry-1.docker.io")
	if got := a.Name(); got != "dockerhub-mirror" {
		t.Fatalf("Name() = %q, want dockerhub-mirror", got)
	}
	if a.Upstream != "registry-1.docker.io" {
		t.Fatalf("Upstream = %q", a.Upstream)
	}
}
