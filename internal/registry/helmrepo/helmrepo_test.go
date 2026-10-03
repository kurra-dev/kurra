package helmrepo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

var basic = registry.Credential{Scheme: "basic", Username: "u", Password: "p"}

func fetchBody(t *testing.T, a *Adapter, cred *registry.Credential) (string, error) {
	t.Helper()
	art := registry.Artifact{Ecosystem: "helm", Name: "nginx", Version: "1.0.0", Path: "nginx-1.0.0.tgz"}
	var rc io.ReadCloser
	var err error
	if cred != nil {
		rc, err = a.FetchWithCredential(t.Context(), art, *cred)
	} else {
		rc, err = a.Fetch(t.Context(), art)
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(rc)
	return string(b), nil
}

func TestFetchMetadata_IndexOnlyWithCredentialAndValidator(t *testing.T) {
	var gotAuth, gotETag, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotETag, gotPath = r.Header.Get("Authorization"), r.Header.Get("If-None-Match"), r.URL.Path
		if gotETag == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte("apiVersion: v1\n"))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL+"/stable/", srv.Client())
	art := registry.Artifact{Path: IndexPath}

	res, err := a.FetchMetadata(t.Context(), art, &basic, "")
	if err != nil || res.StatusCode != 200 || string(res.Body) != "apiVersion: v1\n" || res.ETag != `"v1"` {
		t.Fatalf("fetch = %+v, %v", res, err)
	}
	if gotPath != "/stable/index.yaml" || gotAuth == "" {
		t.Fatalf("path %q, authorization %q", gotPath, gotAuth)
	}
	if res, err = a.FetchMetadata(t.Context(), art, nil, `"v1"`); err != nil || !res.NotModified || gotAuth != "" {
		t.Fatalf("conditional fetch = %+v, %v (authorization %q)", res, err, gotAuth)
	}
	if _, err = a.FetchMetadata(t.Context(), registry.Artifact{Path: "other.yaml"}, nil, ""); err == nil {
		t.Fatal("a path other than the index was fetched")
	}
}

func TestFetchMetadata_ThrottleIsAnErrorWithRetryAfterAndBodyIsBounded(t *testing.T) {
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	art := registry.Artifact{Path: IndexPath}

	for _, status = range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		_, err := a.FetchMetadata(t.Context(), art, nil, "")
		var st *registry.ErrUpstreamStatus
		if !errors.As(err, &st) || st.StatusCode != status || st.RetryAfter.Seconds() != 7 {
			t.Fatalf("status %d: err = %v", status, err)
		}
	}
	status = http.StatusOK
	a.MaxMetadataBytes = 5
	if _, err := a.FetchMetadata(t.Context(), art, nil, ""); !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("oversized index: %v", err)
	}
}

func TestFetch_CredentialGoesOnlyToTheRepositorysOrigin(t *testing.T) {
	var ownAuth, otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("other"))
	}))
	defer other.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ownAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/stable/redirect" {
			http.Redirect(w, r, other.URL+"/x", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte("own"))
	}))
	defer own.Close()

	a := NewForUpstream(own.URL+"/stable", own.Client())
	target := own.URL + "/stable/c.tgz"
	a.Resolve = func(context.Context, registry.Artifact) (string, error) { return target, nil }

	// On the repository's own origin the credential is sent.
	if body, err := fetchBody(t, a, &basic); err != nil || body != "own" || ownAuth == "" {
		t.Fatalf("own origin: %q, %v, authorization %q", body, err, ownAuth)
	}
	// Anonymous stays anonymous.
	if _, err := fetchBody(t, a, nil); err != nil || ownAuth != "" {
		t.Fatalf("anonymous: %v, authorization %q", err, ownAuth)
	}

	// A host that is not listed is refused before any request.
	target = other.URL + "/c.tgz"
	otherAuth = "untouched"
	if _, err := fetchBody(t, a, &basic); !errors.Is(err, ErrChartHostNotAllowed) || otherAuth != "untouched" {
		t.Fatalf("unlisted host: %v (request made: %v)", err, otherAuth != "untouched")
	}

	// A listed host is fetched, and never with the credential: the same
	// hostname on another port is another origin.
	u, _ := url.Parse(other.URL)
	a.ChartHosts = []string{u.Host}
	if body, err := fetchBody(t, a, &basic); err != nil || body != "other" || otherAuth != "" {
		t.Fatalf("listed host: %q, %v, authorization %q", body, err, otherAuth)
	}
	a.ChartHosts = []string{u.Hostname()}
	if _, err := fetchBody(t, a, &basic); err != nil || otherAuth != "" {
		t.Fatalf("listed by host name: %v, authorization %q", err, otherAuth)
	}

	// A redirect from the repository to another origin is followed without
	// the credential.
	target = own.URL + "/stable/redirect"
	if body, err := fetchBody(t, a, &basic); err != nil || body != "other" || ownAuth == "" || otherAuth != "" {
		t.Fatalf("redirect: %q, %v, own %q, other %q", body, err, ownAuth, otherAuth)
	}
}

func TestFetch_RefusesWhatIsNotAnHTTPChartURL(t *testing.T) {
	a := NewForUpstream("https://charts.example.com", http.DefaultClient)
	for _, target := range []string{"file:///etc/passwd", "ftp://charts.example.com/a.tgz", "https://user:pw@charts.example.com/a.tgz", "https:///a.tgz", "::bad"} {
		a.Resolve = func(context.Context, registry.Artifact) (string, error) { return target, nil }
		if _, err := fetchBody(t, a, nil); err == nil {
			t.Errorf("%q was fetched", target)
		}
	}
	a.Resolve = nil
	if _, err := fetchBody(t, a, nil); err == nil {
		t.Error("fetched without a resolver")
	}
}

func TestFetch_NotInTheIndexIsA404AndStatusesAreTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/forbidden" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())

	a.Resolve = func(context.Context, registry.Artifact) (string, error) { return "", ErrChartNotFound }
	var st *registry.ErrUpstreamStatus
	if _, err := fetchBody(t, a, nil); !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("not in the index: %v", err)
	}
	for path, want := range map[string]int{"/missing.tgz": 404, "/forbidden": 403} {
		a.Resolve = func(context.Context, registry.Artifact) (string, error) { return srv.URL + path, nil }
		if _, err := fetchBody(t, a, nil); !errors.As(err, &st) || st.StatusCode != want {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

func TestOrigin_IgnoresCaseAndDefaultPorts(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"https://Charts.example.com/a", "https://charts.example.com:443/b", true},
		{"http://charts.example.com", "http://charts.example.com:80", true},
		{"https://charts.example.com", "http://charts.example.com", false},
		{"https://charts.example.com", "https://charts.example.com:8443", false},
		{"https://charts.example.com", "https://other.example.com", false},
	} {
		a, _ := url.Parse(tc.a)
		b, _ := url.Parse(tc.b)
		if SameOrigin(a, b) != tc.same {
			t.Errorf("SameOrigin(%s, %s) = %v", tc.a, tc.b, !tc.same)
		}
	}
}
