package composer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func newTestAdapter(upstream string, client *http.Client) *Adapter {
	return NewForUpstream(upstream, client)
}

func TestAdapterFetch_DistDownload(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte("zip-bytes"))
	}))
	defer upstream.Close()

	// art.Path is the whole dist URL; the repository's own URL is only the
	// origin the credential may go to.
	a := newTestAdapter("https://repo.packagist.org", upstream.Client())
	art := registry.Artifact{Ecosystem: "composer", Name: "vendor/pkg", Path: upstream.URL + "/archive/v1.0.0.zip"}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()

	if string(body) != "zip-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/archive/v1.0.0.zip"; gotPath != want {
		t.Fatalf("upstream request path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetch_UpstreamNotFound(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()

	a := newTestAdapter("https://repo.packagist.org", upstream.Client())
	art := registry.Artifact{Ecosystem: "composer", Path: upstream.URL + "/missing.zip"}

	_, err := a.Fetch(context.Background(), art)
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want an upstream 404", err)
	}
}

func TestAdapterFetch_RejectsNonHTTPURL(t *testing.T) {
	a := newTestAdapter("https://repo.packagist.org", nil)
	for _, target := range []string{"file:///etc/passwd", "ftp://example.com/x.zip", "not a url", "https:///nohost"} {
		if _, err := a.Fetch(context.Background(), registry.Artifact{Ecosystem: "composer", Path: target}); err == nil {
			t.Fatalf("Fetch(%q) succeeded", target)
		}
	}
}

// The credential goes to the repository's own origin and to no other host,
// whichever host the dist URL names.
func TestAdapterFetchWithCredential_OnlySameOrigin(t *testing.T) {
	var gotAuth []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("zip"))
	})
	own := httptest.NewServer(handler)
	defer own.Close()
	other := httptest.NewServer(handler)
	defer other.Close()

	a := newTestAdapter(own.URL, nil)
	cred := registry.Credential{Scheme: "basic", Username: "deploy", Password: "secret"}

	for _, target := range []string{own.URL + "/dist/a.zip", other.URL + "/dist/b.zip"} {
		rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Ecosystem: "composer", Path: target}, cred)
		if err != nil {
			t.Fatalf("FetchWithCredential(%s): %v", target, err)
		}
		_ = rc.Close()
	}
	if len(gotAuth) != 2 {
		t.Fatalf("got %d requests, want 2", len(gotAuth))
	}
	if !strings.HasPrefix(gotAuth[0], "Basic ") {
		t.Fatalf("own-origin request Authorization = %q, want Basic", gotAuth[0])
	}
	if gotAuth[1] != "" {
		t.Fatalf("a second host received Authorization %q", gotAuth[1])
	}
}

func TestAdapterFetch_ResolveFindsTheURL(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte("zip"))
	}))
	defer upstream.Close()

	a := newTestAdapter(upstream.URL, nil)
	a.Resolve = func(_ context.Context, art registry.Artifact) (string, error) {
		return upstream.URL + "/resolved/" + art.Path, nil
	}
	rc, err := a.Fetch(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "ref.zip"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	_ = rc.Close()
	if gotPath != "/resolved/ref.zip" {
		t.Fatalf("upstream path = %q", gotPath)
	}

	a.Resolve = func(context.Context, registry.Artifact) (string, error) { return "", ErrDistNotFound }
	_, err = a.Fetch(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "ref.zip"})
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want an upstream 404", err)
	}
}

// A rate-limited download (GitHub's 403 with X-RateLimit-Remaining 0, or a 429)
// becomes a 503 carrying the reset time, which Composer retries on.
func TestAdapterFetch_RateLimitIsA503WithReset(t *testing.T) {
	reset := time.Now().Add(90 * time.Second).Unix()
	cases := map[string]http.HandlerFunc{
		"github 403": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			w.WriteHeader(http.StatusForbidden)
		},
		"429 with Retry-After": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		},
	}
	for name, handler := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(handler)
			defer srv.Close()
			_, err := newTestAdapter(srv.URL, nil).Fetch(context.Background(), registry.Artifact{Ecosystem: "composer", Path: srv.URL + "/x.zip"})
			var st *registry.ErrUpstreamStatus
			if !errors.As(err, &st) || st.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("err = %v, want a 503 status error", err)
			}
			if st.RetryAfter <= 0 {
				t.Fatalf("RetryAfter = %v, want a positive delay", st.RetryAfter)
			}
		})
	}

	t.Run("plain 403 stays 403", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
		defer srv.Close()
		_, err := newTestAdapter(srv.URL, nil).Fetch(context.Background(), registry.Artifact{Ecosystem: "composer", Path: srv.URL + "/x.zip"})
		var st *registry.ErrUpstreamStatus
		if !errors.As(err, &st) || st.StatusCode != http.StatusForbidden {
			t.Fatalf("err = %v, want a 403 status error", err)
		}
	})
}

func TestAdapterFetchMetadata_PackagesJSON(t *testing.T) {
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"pkgs-abc"`)
		_, _ = w.Write([]byte(`{"packages":[]}`))
	}))
	defer upstream.Close()

	a := newTestAdapter(upstream.URL+"/", upstream.Client())
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "packages.json"}, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if res.StatusCode != http.StatusOK || string(res.Body) != `{"packages":[]}` || res.ETag != `"pkgs-abc"` {
		t.Fatalf("unexpected result %+v", res)
	}
	if want := "/packages.json"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
}

func TestAdapterFetchMetadata_P2AttachesCredentialAndConditionalHeader(t *testing.T) {
	var gotUser, gotPass, gotIfNoneMatch, gotPath string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNotModified)
	}))
	defer upstream.Close()

	a := newTestAdapter(upstream.URL, upstream.Client())
	art := registry.Artifact{Ecosystem: "composer", Path: "p2/vendor/pkg.json"}
	res, err := a.FetchMetadata(context.Background(), art,
		&registry.Credential{Scheme: "basic", Username: "deploy", Password: "vendor-token"}, `"p2-abc"`)
	if err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if !gotOK || gotUser != "deploy" || gotPass != "vendor-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
	if gotIfNoneMatch != `"p2-abc"` {
		t.Fatalf("If-None-Match = %q, want %q", gotIfNoneMatch, `"p2-abc"`)
	}
	if want := "/p2/vendor/pkg.json"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if !res.NotModified || res.StatusCode != http.StatusNotModified {
		t.Fatalf("expected a NotModified result, got %+v", res)
	}
}

func TestAdapterFetchMetadata_NoCredentialSendsNoAuthorization(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	a := newTestAdapter(upstream.URL, nil)
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "packages.json"}, nil, ""); err != nil {
		t.Fatalf("FetchMetadata: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization = %q, want none", gotAuth)
	}
}

func TestAdapterFetchMetadata_NonOKPassedThroughWithoutError(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()

	a := newTestAdapter(upstream.URL, upstream.Client())
	art := registry.Artifact{Ecosystem: "composer", Path: "p2/vendor/nonexistent.json"}
	res, err := a.FetchMetadata(context.Background(), art, nil, "")
	if err != nil {
		t.Fatalf("FetchMetadata: unexpected error for a non-200 status: %v", err)
	}
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", res.StatusCode)
	}
}

func TestAdapterFetchMetadata_RejectsOtherPaths(t *testing.T) {
	a := newTestAdapter("https://repo.packagist.org", nil)
	for _, p := range []string{"", "../packages.json", "p2/vendor.json", "p2/a/b/c.json", "api/security-advisories", "p2/a/b.txt", "https://evil.example/x"} {
		if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "composer", Path: p}, nil, ""); err == nil {
			t.Fatalf("FetchMetadata(%q) succeeded", p)
		}
	}
}

func TestAdapterFetchMetadata_BodyOverLimitIsAnError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer upstream.Close()

	a := newTestAdapter(upstream.URL, nil)
	a.MaxMetadataBytes = 50
	_, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "composer", Path: "packages.json"}, nil, "")
	if !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestName(t *testing.T) {
	if got := newTestAdapter("https://repo.packagist.org", nil).Name(); got != "composer" {
		t.Fatalf("Name() = %q, want %q", got, "composer")
	}
}

func TestUpstreamHost(t *testing.T) {
	cases := []struct {
		upstream string
		want     string
	}{
		{"https://repo.packagist.org", "repo.packagist.org"},
		{"https://satis.example.com/repo", "satis.example.com"},
		{"not-a-url", "not-a-url"}, // malformed input degrades to the raw string, not a panic
	}
	for _, tc := range cases {
		if got := newTestAdapter(tc.upstream, nil).UpstreamHost(); got != tc.want {
			t.Fatalf("UpstreamHost(%q) = %q, want %q", tc.upstream, got, tc.want)
		}
	}

	a := newTestAdapter("https://repo.packagist.org", nil)
	a.RateHost = "codeload.github.com"
	if got := a.UpstreamHost(); got != "codeload.github.com" {
		t.Fatalf("UpstreamHost with RateHost = %q", got)
	}
}
