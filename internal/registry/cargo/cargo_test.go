package cargo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestIndexPath(t *testing.T) {
	cases := map[string]string{
		"a":      "1/a",
		"io":     "2/io",
		"foo":    "3/f/foo",
		"libc":   "li/bc/libc",
		"cfg-if": "cf/g-/cfg-if",
		"LibC":   "li/bc/libc", // always lowercased, regardless of input case
		"":       "",
	}
	for name, want := range cases {
		if got := IndexPath(name); got != want {
			t.Errorf("IndexPath(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestAdapterFetch_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/libc/0.2.0/download" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte("crate-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	rc, err := a.Fetch(context.Background(), registry.Artifact{Ecosystem: "cargo", Name: "libc", Version: "0.2.0"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer rc.Close()

	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "crate-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
}

func TestAdapterFetchWithCredential_AttachesBearerAuth(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("crate-bytes"))
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, IndexUpstream: srv.URL, Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "cargo", Name: "libc", Version: "0.2.0"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "bearer", Token: "crates-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if gotAuth != "Bearer crates-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "does-not-exist", Version: "0.0.0"}); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte(`{"name":"libc","vers":"0.2.169"}`))
	}))
	defer srv.Close()

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "libc"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"name":"libc","vers":"0.2.169"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	if res.NotModified {
		t.Fatal("NotModified should be false for a fresh 200")
	}
	if want := "/" + IndexPath("libc"); gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_AttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotAuth, gotIfNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "libc"},
		&registry.Credential{Scheme: "bearer", Token: "crates-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if gotAuth != "Bearer crates-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if gotIfNoneMatch != `"abc123"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"abc123"`)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
	if len(res.Body) != 0 {
		t.Fatalf("expected no body on a 304, got %q", res.Body)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`not found`))
	}))
	defer srv.Close()

	a := &Adapter{IndexUpstream: srv.URL, Client: srv.Client()}
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "does-not-exist"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
	if string(res.Body) != `not found` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
}

func TestName(t *testing.T) {
	if (&Adapter{}).Name() != "cargo" {
		t.Fatal(`expected ecosystem name "cargo"`)
	}
}

func TestNew(t *testing.T) {
	a := New()
	if a.Upstream != defaultUpstream {
		t.Fatalf("expected default upstream %q, got %q", defaultUpstream, a.Upstream)
	}
	if a.IndexUpstream != defaultIndexUpstream {
		t.Fatalf("expected default index upstream %q, got %q", defaultIndexUpstream, a.IndexUpstream)
	}
	if a.Client != http.DefaultClient {
		t.Fatal("expected New to use http.DefaultClient")
	}
}

func TestNormalizeIndexURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://index.crates.io":           "https://index.crates.io",
		"sparse+https://index.crates.io/":   "https://index.crates.io",
		" sparse+http://host:8080/idx// ":   "http://host:8080/idx",
		"":                                  "",
		"https://private.example/registry/": "https://private.example/registry",
	} {
		if got := NormalizeIndexURL(in); got != want {
			t.Errorf("NormalizeIndexURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDownloadURL(t *testing.T) {
	cases := []struct {
		name, template, crate, version, cksum string
		want                                  string
		wantErr                               bool
	}{
		{name: "no marker appends the default", template: "https://static.crates.io/crates", crate: "libc", version: "0.2.0",
			want: "https://static.crates.io/crates/libc/0.2.0/download"},
		{name: "trailing slash", template: "https://dl.example/", crate: "libc", version: "0.2.0",
			want: "https://dl.example/libc/0.2.0/download"},
		{name: "crate and version", template: "https://dl.example/{crate}/{crate}-{version}.crate", crate: "libc", version: "0.2.0",
			want: "https://dl.example/libc/libc-0.2.0.crate"},
		{name: "prefix", template: "https://dl.example/{prefix}/{crate}", crate: "Serde", version: "1.0.0",
			want: "https://dl.example/Se/rd/Serde"},
		{name: "lowerprefix", template: "https://dl.example/{lowerprefix}/{crate}", crate: "Serde", version: "1.0.0",
			want: "https://dl.example/se/rd/Serde"},
		{name: "short names", template: "https://dl.example/{prefix}/{crate}", crate: "io", version: "1.0.0",
			want: "https://dl.example/2/io"},
		{name: "three letters", template: "https://dl.example/{prefix}/{crate}", crate: "foo", version: "1.0.0",
			want: "https://dl.example/3/f/foo"},
		{name: "checksum", template: "https://dl.example/{sha256-checksum}", crate: "libc", version: "0.2.0", cksum: "abc",
			want: "https://dl.example/abc"},
		{name: "checksum unknown", template: "https://dl.example/{sha256-checksum}", crate: "libc", version: "0.2.0", wantErr: true},
		{name: "no location", template: "", crate: "libc", version: "0.2.0", wantErr: true},
		{name: "not http", template: "ftp://dl.example/crates", crate: "libc", version: "0.2.0", wantErr: true},
		{name: "userinfo", template: "https://user:pw@dl.example/crates", crate: "libc", version: "0.2.0", wantErr: true},
		{name: "values are escaped", template: "https://dl.example/{crate}/{version}", crate: "a?b#c", version: "1/../x",
			want: "https://dl.example/a%3Fb%23c/1%2F..%2Fx"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := downloadURL(tc.template, tc.crate, tc.version, tc.cksum)
			if tc.wantErr {
				if !errors.Is(err, ErrNoDownloadURL) {
					t.Fatalf("err = %v, want ErrNoDownloadURL", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("downloadURL = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A credential belongs to the index's origin: a crate announced on another
// host is fetched without it.
func TestAdapterFetchWithCredential_NotSentToAnotherHost(t *testing.T) {
	var got string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("crate"))
	}))
	defer cdn.Close()
	index := httptest.NewServer(http.NotFoundHandler())
	defer index.Close()

	a := NewForUpstream("sparse+"+index.URL+"/", cdn.Client()).WithDownload(cdn.URL + "/dl")
	rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Name: "libc", Version: "0.2.0"}, registry.Credential{Scheme: "raw", Token: "secret"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()
	if got != "" {
		t.Fatalf("download host saw Authorization %q, want none", got)
	}
}

func TestAdapterFetchWithCredential_RawSchemeOnTheIndexOrigin(t *testing.T) {
	var gotIndex, gotDownload string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			gotDownload = r.Header.Get("Authorization")
		} else {
			gotIndex = r.Header.Get("Authorization")
		}
		_, _ = w.Write([]byte("body"))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client()).WithDownload(srv.URL + "/dl")
	cred := registry.Credential{Scheme: "raw", Token: "secret"}
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "libc"}, &cred, ""); err != nil {
		t.Fatal(err)
	}
	rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Name: "libc", Version: "0.2.0"}, cred)
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	if gotIndex != "secret" || gotDownload != "secret" {
		t.Fatalf("Authorization on index = %q, download = %q; want the raw token on both", gotIndex, gotDownload)
	}
}

func TestAdapterFetchMetadata_ConfigPath(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"dl":"x"}`))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: ConfigPath}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/config.json" {
		t.Fatalf("upstream path = %q, want /config.json", gotPath)
	}
}

func TestAdapterFetchMetadata_OversizeBodyIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	a.MaxMetadataBytes = 10
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "libc"}, nil, ""); err == nil {
		t.Fatal("expected an error for a body over the cap")
	}
}

func TestAdapterFetch_NoDownloadLocationIsAnError(t *testing.T) {
	a := NewForUpstream("https://index.example", nil)
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "libc", Version: "0.2.0"}); !errors.Is(err, ErrNoDownloadURL) {
		t.Fatalf("err = %v, want ErrNoDownloadURL", err)
	}
}

// Each upstream has its own rate-limit bucket, and a download host that is not
// the index's has its own too.
func TestUpstreamHost(t *testing.T) {
	a := NewForUpstream("sparse+https://index.example:8443/path/", nil)
	if got := a.UpstreamHost(); got != "index.example:8443" {
		t.Fatalf("UpstreamHost = %q", got)
	}
	if got := a.WithDownload("https://cdn.example/crates").UpstreamHost(); got != "cdn.example" {
		t.Fatalf("download UpstreamHost = %q", got)
	}
	other := NewForUpstream("https://other.example", nil)
	if a.UpstreamHost() == other.UpstreamHost() {
		t.Fatal("two upstreams share a rate-limit key")
	}
}

func TestValidNameAndVersion(t *testing.T) {
	for _, ok := range []string{"serde", "Serde_json", "cfg-if", "a", "x86_64"} {
		if !ValidName(ok) {
			t.Errorf("ValidName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "a/b", "a?b", "a#b", "..", "a b", "ü", "a%2fb", strings.Repeat("a", 65)} {
		if ValidName(bad) {
			t.Errorf("ValidName(%q) = true", bad)
		}
	}
	for _, ok := range []string{"1.0.0", "0.2.169", "1.0.0-alpha.1", "1.0.0+build.5"} {
		if !ValidVersion(ok) {
			t.Errorf("ValidVersion(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "1/2", "1.0.0?x", "..", "1..0", "1 0", "1.0.0:x"} {
		if ValidVersion(bad) {
			t.Errorf("ValidVersion(%q) = true", bad)
		}
	}
}
