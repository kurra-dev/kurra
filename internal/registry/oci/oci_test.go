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
// in for a JoinName registry host.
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

	a := &Adapter{ecosystem: "docker", Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      JoinName(testHost(t, upstream), "library/alpine"),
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

	a := &Adapter{ecosystem: "helm", Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "helm",
		Name:      JoinName(testHost(t, upstream), "myorg/mychart"),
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

func TestAdapterFetch_UpstreamUnauthorized(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://auth.example/token",service="example"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      JoinName(testHost(t, upstream), "library/alpine"),
		Path:      "manifests/latest",
	}

	// This is the expected, documented gap: Fetch is anonymous-only, so a
	// registry that requires the challenge-response flow (Docker Hub,
	// private repos) surfaces as an error here rather than being handled.
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a 401 upstream response")
	}
}

func TestAdapterFetch_BadName(t *testing.T) {
	a := &Adapter{ecosystem: "docker", Client: http.DefaultClient}
	art := registry.Artifact{Ecosystem: "docker", Name: "no-slash-here", Path: "blobs/sha256:aaaa"}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a name with no registry host prefix")
	}
}

func TestJoinNameSplitName_RoundTrip(t *testing.T) {
	name := JoinName("ghcr.io", "homebrew/core/curl")
	if name != "ghcr.io/homebrew/core/curl" {
		t.Fatalf("JoinName = %q", name)
	}
	host, repo, ok := SplitName(name)
	if !ok || host != "ghcr.io" || repo != "homebrew/core/curl" {
		t.Fatalf("SplitName = (%q, %q, %v)", host, repo, ok)
	}
}

func TestNewDockerNewHelm_Names(t *testing.T) {
	if got := NewDocker().Name(); got != "docker" {
		t.Fatalf("NewDocker().Name() = %q, want docker", got)
	}
	if got := NewHelm().Name(); got != "helm" {
		t.Fatalf("NewHelm().Name() = %q, want helm", got)
	}
}
