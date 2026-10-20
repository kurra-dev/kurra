package pypi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// filePath is the Path of a file on srv's own host.
func filePath(srv *httptest.Server, rest string) string {
	u, _ := url.Parse(srv.URL)
	return u.Scheme + "/" + u.Host + "/" + rest
}

func TestAdapterFetch_OK(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte("wheel-bytes"))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: filePath(srv, "packages/aa/requests-2.31.0.whl")}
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

func TestAdapterFetchWithCredential_AttachesBasicAuthOnUpstreamHost(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("wheel-bytes"))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: filePath(srv, "packages/aa/requests-2.31.0.whl")}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "__token__", Password: "pypi-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "__token__" || gotPass != "pypi-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

// The credential goes only to files below the upstream's own path; anything
// else on that host is fetched without it, and only when the host is allowed.
func TestAdapterFetchWithCredential_OnlyBelowTheIndexPath(t *testing.T) {
	var sawAuth, sawPath string
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		sawAuth, sawPath = r.Header.Get("Authorization"), r.URL.Path
		w.Write([]byte("bytes"))
	}))
	defer srv.Close()
	cred := registry.Credential{Scheme: "bearer", Token: "secret"}
	const base = "/artifactory/api/pypi/repo"

	run := func(rest, upstreamPath string, c *registry.Credential, allow func(context.Context, string) (bool, error)) (int, error) {
		hits, sawAuth, sawPath = 0, "", ""
		a := NewForUpstream(srv.URL+upstreamPath, srv.Client())
		a.AllowFileHost = allow
		art := registry.Artifact{Ecosystem: "pypi", Name: "x", Path: filePath(srv, rest)}
		var rc io.ReadCloser
		var err error
		if c == nil {
			rc, err = a.Fetch(context.Background(), art)
		} else {
			rc, err = a.FetchWithCredential(context.Background(), art, *c)
		}
		if err == nil {
			rc.Close()
		}
		return hits, err
	}
	allowAll := func(context.Context, string) (bool, error) { return true, nil }

	t.Run("below the index path gets the credential", func(t *testing.T) {
		if _, err := run("artifactory/api/pypi/repo/packages/x.whl", base, &cred, nil); err != nil || sawAuth != "Bearer secret" {
			t.Fatalf("err=%v auth=%q", err, sawAuth)
		}
	})
	for _, rest := range []string{
		"artifactory/api/pypi/other/packages/x.whl",
		"artifactory/api/pypi/repo-evil/x.whl",
		"artifactory/api/pypi/REPO/x.whl",
		"artifactory/api/pypi/repo/..;/other-repo/x.whl",
		"artifactory/api/pypi/repo;x=y/x.whl",
		"artifactory/api/pypi/repo/%2e%2e/other/x.whl",
		"artifactory/api/pypi/repo/a\\b.whl",
		"artifactory/other-repo/x.whl",
		"x.whl",
	} {
		t.Run("outside: "+rest, func(t *testing.T) {
			if h, err := run(rest, base, &cred, nil); err == nil || h != 0 {
				t.Fatalf("no allowed file host: err=%v hits=%d, want a refusal with no request", err, h)
			}
			if _, err := run(rest, base, &cred, allowAll); err != nil || sawAuth != "" {
				t.Fatalf("allowed file host: err=%v auth=%q, want an anonymous fetch", err, sawAuth)
			}
		})
	}
	t.Run("a root upstream covers every path", func(t *testing.T) {
		if _, err := run("any/where/x.whl", "", &cred, nil); err != nil || sawAuth != "Bearer secret" {
			t.Fatalf("err=%v auth=%q", err, sawAuth)
		}
	})
	t.Run("a trailing slash on the upstream changes nothing", func(t *testing.T) {
		if _, err := run("artifactory/api/pypi/repo/x.whl", base+"/", &cred, nil); err != nil || sawAuth != "Bearer secret" {
			t.Fatalf("err=%v auth=%q", err, sawAuth)
		}
	})
	t.Run("an anonymous fetch outside the path is unchanged", func(t *testing.T) {
		if _, err := run("artifactory/other/x.whl", base, nil, nil); err != nil || sawPath != "/artifactory/other/x.whl" || sawAuth != "" {
			t.Fatalf("err=%v path=%q auth=%q", err, sawPath, sawAuth)
		}
	})
}

// A file host the index names is fetched without the registry's credential,
// and only when the host is allowed.
func TestAdapterFetch_OtherHost(t *testing.T) {
	var sawAuth string
	var hits int
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		sawAuth = r.Header.Get("Authorization")
		w.Write([]byte("cdn-bytes"))
	}))
	defer files.Close()
	index := httptest.NewServer(http.NotFoundHandler())
	defer index.Close()

	a := NewForUpstream(index.URL, index.Client())
	art := registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: filePath(files, "packages/requests-1.0.whl")}
	cred := registry.Credential{Scheme: "bearer", Password: "secret"}

	// Not allowed: refused as a 404 without contacting the host.
	var st *registry.ErrUpstreamStatus
	if _, err := a.FetchWithCredential(context.Background(), art, cred); !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("an unlisted host: err = %v, want a 404 status error", err)
	}
	if hits != 0 {
		t.Fatalf("an unlisted host was contacted %d times", hits)
	}

	var asked string
	a.AllowFileHost = func(_ context.Context, origin string) (bool, error) {
		asked = origin
		return true, nil
	}
	rc, err := a.FetchWithCredential(context.Background(), art, cred)
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "cdn-bytes" || asked != strings.ToLower(files.URL) {
		t.Fatalf("body = %q, asked about %q", body, asked)
	}
	if sawAuth != "" {
		t.Fatalf("the registry credential reached another host: %q", sawAuth)
	}

	// A failing lookup is an error, not a refusal.
	boom := errors.New("lookup failed")
	a.AllowFileHost = func(context.Context, string) (bool, error) { return false, boom }
	if _, err := a.Fetch(context.Background(), art); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the lookup error", err)
	}
}

func TestAdapterFetch_RejectsBadPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL)
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	for _, p := range []string{
		"", "packages/x.whl", "ftp/host/x.whl", "http/host", "http//x.whl",
		"http/host/../x.whl", "http/host/a/./x.whl",
	} {
		var st *registry.ErrUpstreamStatus
		if _, err := a.Fetch(context.Background(), registry.Artifact{Path: p}); !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
			t.Errorf("Fetch(%q) err = %v, want a 404 status error", p, err)
		}
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.Fetch(context.Background(), registry.Artifact{Path: filePath(srv, "does-not-exist.whl")}); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetchMetadata_OK(t *testing.T) {
	var gotPath, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		w.Header().Set("ETag", `"abc123"`)
		w.Write([]byte(`{"name":"requests"}`))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL+"/", srv.Client())
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "requests"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if string(res.Body) != `{"name":"requests"}` {
		t.Fatalf("unexpected body: %q", res.Body)
	}
	if res.ContentType != "application/vnd.pypi.simple.v1+json" {
		t.Fatalf("ContentType = %q, want application/vnd.pypi.simple.v1+json", res.ContentType)
	}
	if res.ETag != `"abc123"` {
		t.Fatalf("ETag = %q, want %q", res.ETag, `"abc123"`)
	}
	if gotPath != "/simple/requests/" {
		t.Fatalf("upstream path = %q, want /simple/requests/", gotPath)
	}
	// JSON first, either HTML form as a fallback for upstreams without PEP 691.
	if want := "application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html;q=0.2, text/html;q=0.1"; gotAccept != want {
		t.Fatalf("Accept header = %q, want %q", gotAccept, want)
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

	a := NewForUpstream(srv.URL, srv.Client())
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "requests"},
		&registry.Credential{Scheme: "basic", Username: "__token__", Password: "pypi-token"}, `"abc123"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "__token__" || gotPass != "pypi-token" {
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
		w.Write([]byte(`not found`))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "does-not-exist"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestAdapterFetchMetadata_BodyOverLimitFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()

	a := NewForUpstream(srv.URL, srv.Client())
	a.MaxMetadataBytes = 10
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "big"}, nil, ""); err == nil {
		t.Fatal("expected an error for a page over the limit")
	}
}

func TestUpstreamHost(t *testing.T) {
	if got := NewForUpstream("https://devpi.example:8080/root/pypi/", nil).UpstreamHost(); got != "devpi.example:8080" {
		t.Fatalf("UpstreamHost = %q", got)
	}
}

func TestAdapterExists(t *testing.T) {
	var gotPath, gotAccept, gotAuth string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAccept, gotAuth = r.URL.Path, r.Header.Get("Accept"), r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"name":"x"}`))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "tok"}

	for _, tc := range []struct {
		status    int
		wantFound bool
		wantErr   bool
	}{
		{http.StatusOK, true, false},
		{http.StatusNotFound, false, false},
		{http.StatusInternalServerError, false, true},
		{http.StatusTooManyRequests, false, true},
		{http.StatusForbidden, false, true},
	} {
		status = tc.status
		found, err := a.Exists(context.Background(), registry.Artifact{Name: "requests"}, cred)
		if found != tc.wantFound || (err != nil) != tc.wantErr {
			t.Fatalf("status %d: found=%v err=%v", tc.status, found, err)
		}
		if tc.wantErr {
			var st *registry.ErrUpstreamStatus
			if !errors.As(err, &st) || st.StatusCode != tc.status {
				t.Fatalf("status %d: err = %v, want ErrUpstreamStatus", tc.status, err)
			}
		}
	}
	if gotPath != "/simple/requests/" {
		t.Errorf("path = %q, want /simple/requests/", gotPath)
	}
	if !strings.HasPrefix(gotAccept, "application/vnd.pypi.simple.v1+json") {
		t.Errorf("Accept = %q, want the PEP 691 JSON type first", gotAccept)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q, want the credential", gotAuth)
	}

	// Without a credential the request is anonymous.
	status = http.StatusOK
	if _, err := a.Exists(context.Background(), registry.Artifact{Name: "requests"}, nil); err != nil || gotAuth != "" {
		t.Fatalf("anonymous probe: err=%v auth=%q", err, gotAuth)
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
