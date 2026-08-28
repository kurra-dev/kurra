package maven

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

func TestName(t *testing.T) {
	if got := New().Name(); got != "maven" {
		t.Fatalf("Name() = %q, want %q", got, "maven")
	}
}
