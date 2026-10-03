package nuget

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// discoveredAdapter is an adapter for a feed whose index is at indexURL and
// whose resources are res.
func discoveredAdapter(indexURL string, res Resources) *Adapter {
	a := NewForUpstream(indexURL, nil)
	a.Discover = func(context.Context) (Resources, error) { return res, nil }
	return a
}

// A credential reaches the service index's origin only, not the host the
// index names for packages, registration or search.
func TestAdapter_CredentialIsOriginBound(t *testing.T) {
	var mu sync.Mutex
	auths := map[string][]string{}
	record := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			auths[name] = append(auths[name], r.Header.Get("Authorization"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"versions":[],"data":[]}`))
		})
	}
	feed := httptest.NewServer(record("feed"))
	defer feed.Close()
	other := httptest.NewServer(record("other"))
	defer other.Close()

	res := Resources{
		PackageBase:  feed.URL + "/flat/",
		Registration: other.URL + "/reg/",
		Search:       other.URL + "/query",
	}
	a := discoveredAdapter(feed.URL+"/v3/index.json", res)
	cred := &registry.Credential{Scheme: "bearer", Token: "secret"}
	ctx := context.Background()

	if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: "foo"}, cred, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FetchMetadata(ctx, registry.Artifact{Path: IndexPath}, cred, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FetchMetadata(ctx, registry.Artifact{Name: "foo", Path: RegistrationDir + "index.json"}, cred, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Search(ctx, false, url.Values{"q": {"x"}}, cred); err != nil {
		t.Fatal(err)
	}
	rc, err := a.FetchWithCredential(ctx, registry.Artifact{Name: "foo", Path: "1.0.0/foo.1.0.0.nupkg"}, *cred)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()

	mu.Lock()
	defer mu.Unlock()
	for _, got := range auths["feed"] {
		if got != "Bearer secret" {
			t.Errorf("the index origin saw Authorization %q", got)
		}
	}
	if len(auths["feed"]) != 3 || len(auths["other"]) != 2 {
		t.Fatalf("requests: feed %d, other %d", len(auths["feed"]), len(auths["other"]))
	}
	for _, got := range auths["other"] {
		if got != "" {
			t.Errorf("another origin saw Authorization %q", got)
		}
	}
}

func TestAdapter_PathsAreValidated(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	a := discoveredAdapter(srv.URL+"/v3/index.json", Resources{PackageBase: srv.URL + "/flat/", Registration: srv.URL + "/reg/", Search: srv.URL + "/q"})
	ctx := context.Background()

	for _, art := range []registry.Artifact{
		{Name: "../x", Path: "1.0.0/x.nupkg"},
		{Name: "foo", Path: "../../x"},
		{Name: "foo", Path: "1.0.0//x"},
		{Name: "foo", Path: ""},
		{Name: "foo/bar", Path: "1.0.0/x.nupkg"},
	} {
		if _, err := a.Fetch(ctx, art); err == nil {
			t.Errorf("Fetch(%+v) did not fail", art)
		}
	}
	for _, art := range []registry.Artifact{
		{Name: "../x"},
		{Name: "foo", Path: "other.json"},
		{Name: "foo", Path: RegistrationDir + "../x.json"},
		{Name: "foo", Path: RegistrationDir + "notjson"},
		{Name: "foo", Path: RegistrationSemVer2Dir + "page/1/2"},
	} {
		if _, err := a.FetchMetadata(ctx, art, nil, ""); err == nil {
			t.Errorf("FetchMetadata(%+v) did not fail", art)
		}
	}
	if hit {
		t.Fatal("an invalid path reached the upstream")
	}
}

// A hive the index does not offer, and a search service it lacks, are
// ErrNotOffered without a request.
func TestAdapter_NotOffered(t *testing.T) {
	a := discoveredAdapter("http://127.0.0.1:1/v3/index.json", Resources{PackageBase: "http://127.0.0.1:1/flat/"})
	ctx := context.Background()
	_, err := a.FetchMetadata(ctx, registry.Artifact{Name: "foo", Path: RegistrationSemVer2Dir + "index.json"}, nil, "")
	if !errors.Is(err, ErrNotOffered) {
		t.Errorf("registration: err = %v", err)
	}
	if _, err := a.Search(ctx, true, nil, nil); !errors.Is(err, ErrNotOffered) {
		t.Errorf("autocomplete: err = %v", err)
	}
}

func TestAdapter_SearchMergesParameters(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	a := discoveredAdapter(srv.URL+"/v3/index.json", Resources{PackageBase: srv.URL + "/flat/", Search: srv.URL + "/query?fixed=1"})
	if _, err := a.Search(context.Background(), false, url.Values{"q": {"a b"}}, nil); err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "a b" || got.Get("fixed") != "1" {
		t.Fatalf("query = %v", got)
	}
}

// A gzipped hive document is served decompressed, whether the transport or the
// body is gzip, and what is not gzip is untouched.
func TestAdapter_DecompressesGzippedDocuments(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"count":0}`))
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	a := discoveredAdapter(srv.URL+"/v3/index.json", Resources{PackageBase: srv.URL + "/flat/", Registration: srv.URL + "/reg/"})
	res, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "foo", Path: RegistrationDir + "index.json"}, nil, "")
	if err != nil || string(res.Body) != `{"count":0}` {
		t.Fatalf("body = %q, err = %v", res.Body, err)
	}
}

// A document larger than the cap is an error, not an unbounded read, also
// when it is a small download that expands past the cap.
func TestAdapter_BoundsDocuments(t *testing.T) {
	big := strings.Repeat("a", 2048)
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write([]byte(big))
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/reg/") {
			_, _ = w.Write(zipped.Bytes())
			return
		}
		_, _ = io.WriteString(w, big)
	}))
	defer srv.Close()
	a := discoveredAdapter(srv.URL+"/v3/index.json", Resources{PackageBase: srv.URL + "/flat/", Registration: srv.URL + "/reg/"})
	a.MaxMetadataBytes = 1024
	ctx := context.Background()
	for _, art := range []registry.Artifact{{Path: IndexPath}, {Name: "foo"}, {Name: "foo", Path: RegistrationDir + "index.json"}} {
		if _, err := a.FetchMetadata(ctx, art, nil, ""); !errors.Is(err, registry.ErrTooLarge) {
			t.Errorf("FetchMetadata(%+v): err = %v, want ErrTooLarge", art, err)
		}
	}
}

// The adapter is rate-limited per upstream host, with RateHost overriding it.
func TestAdapter_UpstreamHost(t *testing.T) {
	a := NewForUpstream("https://feed.example/v3/index.json", nil)
	if got := a.UpstreamHost(); got != "feed.example" {
		t.Errorf("UpstreamHost = %q", got)
	}
	a.RateHost = "search"
	if got := a.UpstreamHost(); got != "search" {
		t.Errorf("UpstreamHost with RateHost = %q", got)
	}
	if got := New().UpstreamHost(); got != "api.nuget.org" {
		t.Errorf("default UpstreamHost = %q", got)
	}
}

// Without discovery only the flat container the adapter was built with is
// known, as for the registered default adapter.
func TestAdapter_WithoutDiscoveryNeedsAFlatContainer(t *testing.T) {
	a := NewForUpstream("https://feed.example/v3/index.json", nil)
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "foo", Path: "1.0.0/foo.1.0.0.nupkg"}); !errors.Is(err, ErrNoPackageBase) {
		t.Fatalf("err = %v, want ErrNoPackageBase", err)
	}
}

func TestAdapter_DiscoveryFailureIsReturned(t *testing.T) {
	a := NewForUpstream("https://feed.example/v3/index.json", nil)
	boom := errors.New("boom")
	a.Discover = func(context.Context) (Resources, error) { return Resources{}, boom }
	if _, err := a.Fetch(context.Background(), registry.Artifact{Name: "foo", Path: "1.0.0/foo.1.0.0.nupkg"}); !errors.Is(err, boom) {
		t.Fatalf("Fetch err = %v", err)
	}
	if _, err := a.FetchMetadata(context.Background(), registry.Artifact{Name: "foo"}, nil, ""); !errors.Is(err, boom) {
		t.Fatalf("FetchMetadata err = %v", err)
	}
}
