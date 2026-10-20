package gomod

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestNewForUpstream(t *testing.T) {
	a := NewForUpstream("  https://goproxy.example.com/base/  ", nil)
	if a.Upstream != "https://goproxy.example.com/base" {
		t.Fatalf("Upstream = %q, want the trimmed URL", a.Upstream)
	}
	if a.Client != http.DefaultClient {
		t.Fatal("a nil client falls back to http.DefaultClient")
	}
	client := &http.Client{}
	if NewForUpstream("https://x.example", client).Client != client {
		t.Fatal("the given client is kept")
	}
}

// Each upstream is rate limited by its own host, with a path prefix on the
// upstream URL kept in the request.
func TestAdapter_UpstreamHostAndBasePath(t *testing.T) {
	if got := NewForUpstream("https://goproxy.example.com:8443/base", nil).UpstreamHost(); got != "goproxy.example.com:8443" {
		t.Fatalf("UpstreamHost = %q", got)
	}
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte("v1.0.0\n"))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL+"/repo/go/", srv.Client())
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "example.com/m", Path: "@v/list"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/repo/go/example.com/m/@v/list" {
		t.Fatalf("upstream path = %q", gotPath)
	}
}

// Names and paths are checked before they are put into an upstream URL.
func TestAdapter_RefusesInvalidNamesAndPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected upstream request %s", r.URL.Path)
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	ctx := context.Background()

	for _, art := range []registry.Artifact{
		{Name: "example.com/m", Version: "v1.0.0", Path: "ziphash"},
		{Name: "example.com/m", Version: "v1.0.0", Path: "zip/x"},
		{Name: "", Version: "v1.0.0", Path: "zip"},
		{Name: "example.com//m", Version: "v1.0.0", Path: "zip"},
		{Name: "example.com/../m", Version: "v1.0.0", Path: "zip"},
		{Name: "example.com/m", Version: "", Path: "zip"},
		{Name: "example.com/m", Version: "a/b", Path: "info"},
		{Name: "example.com/m", Version: "..", Path: "info"},
	} {
		if _, err := a.Fetch(ctx, art); err == nil {
			t.Errorf("Fetch(%+v) did not fail", art)
		}
	}
	for _, art := range []registry.Artifact{
		{Name: "example.com/m", Path: "@v/v1.0.0.zip"},
		{Name: "example.com/m", Path: "@latest/x"},
		{Name: "example.com/m", Path: "@v/a/b.info"},
		{Name: "example.com/m", Path: "@v/..info"},
		{Name: "example.com/m", Path: "@v/.info"},
		{Name: "", Path: "@latest"},
		{Name: "example.com/../m", Path: "@latest"},
	} {
		if _, err := a.FetchMetadata(ctx, art, nil, ""); err == nil {
			t.Errorf("FetchMetadata(%+v) did not fail", art)
		}
	}
}

// A metadata document is read with a size cap.
func TestAdapter_FetchMetadataIsBounded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("v1.0.0\n", 100)))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	a.MaxMetadataBytes = 100
	_, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "example.com/m", Path: "@v/list"}, nil, "")
	if !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

// The checksum database adapter fetches from the database's own host path,
// never sends a credential, passes the validator through and is bounded.
func TestSumDB_FetchMetadata(t *testing.T) {
	var gotPath, gotAuth, gotINM string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotINM = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("If-None-Match")
		w.Header().Set("ETag", `"t"`)
		_, _ = w.Write([]byte("tree"))
	}))
	defer srv.Close()

	s := NewSumDB("sum.golang.org", srv.Client())
	s.BaseURL = srv.URL
	cred := &registry.Credential{Scheme: "bearer", Password: "secret"}
	res, err := s.FetchMetadata(context.Background(), registry.Artifact{Path: "lookup/github.com/!acme/x@v1.0.0"}, cred, `"old"`)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/lookup/github.com/!acme/x@v1.0.0" || gotAuth != "" || gotINM != `"old"` {
		t.Fatalf("path = %q, Authorization = %q, If-None-Match = %q", gotPath, gotAuth, gotINM)
	}
	if string(res.Body) != "tree" || res.ETag != `"t"` {
		t.Fatalf("result = %+v", res)
	}
	if s.UpstreamHost() != "sum.golang.org" || s.Name() != "go" {
		t.Fatalf("host %q, name %q", s.UpstreamHost(), s.Name())
	}
	if _, err := s.Fetch(context.Background(), registry.Artifact{}); err == nil {
		t.Fatal("Fetch must be refused: the database is read as metadata")
	}

	s.MaxMetadataBytes = 2
	if _, err := s.FetchMetadata(context.Background(), registry.Artifact{Path: "latest"}, nil, ""); !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
