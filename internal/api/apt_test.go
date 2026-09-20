package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func TestAptIsByHash(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"dists/bookworm/InRelease", false},
		{"dists/bookworm/Release", false},
		{"dists/bookworm/Release.gpg", false},
		{"dists/bookworm/main/binary-amd64/Packages", false},
		{"dists/bookworm/main/binary-amd64/Packages.gz", false},
		{"dists/bookworm/main/binary-amd64/by-hash/SHA256/deadbeef", true},
	}
	for _, c := range cases {
		if got := aptIsByHash(c.path); got != c.want {
			t.Errorf("aptIsByHash(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestAptParsePoolFilename(t *testing.T) {
	cases := []struct {
		path        string
		wantName    string
		wantVersion string
		wantOK      bool
	}{
		{"pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb", "bash", "5.2.15-2+b2", true},
		{"pool/main/g/gcc-12/gcc-12_12.2.0-14_amd64.deb", "gcc-12", "12.2.0-14", true},
		{"pool/main/b/bash/bash_5.2.15-2+b2.dsc", "", "", false}, // source package, v1 gap
		{"pool/main/b/bash/malformed.deb", "", "", false},
	}
	for _, c := range cases {
		name, version, ok := aptParsePoolFilename(c.path)
		if ok != c.wantOK || name != c.wantName || version != c.wantVersion {
			t.Errorf("aptParsePoolFilename(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.path, name, version, ok, c.wantName, c.wantVersion, c.wantOK)
		}
	}
}

// fakeAptUpstreamStore is a working in-memory aptupstream.Store standing
// in for the postgres implementation — shared across this package's apt
// tests (aptHandler's own tests here only ever use set/GetUpstreamBySlug;
// admin.go's apt CRUD handler tests in admin_test.go exercise the rest),
// same "just enough, but real" posture as this package's other fake
// stores (fakeCredentialStore, fakeUsageStore in maven_test.go).
type fakeAptUpstreamStore struct {
	byID   map[string]aptupstream.Upstream
	nextID int
}

func newFakeAptUpstreamStore() *fakeAptUpstreamStore {
	return &fakeAptUpstreamStore{byID: make(map[string]aptupstream.Upstream)}
}

// set pre-seeds a row with a caller-chosen ID, for tests that need to
// know the ID up front rather than one CreateUpstream assigns.
func (s *fakeAptUpstreamStore) set(tenantID, slug string, up aptupstream.Upstream) {
	up.TenantID = tenantID
	up.Slug = slug
	s.byID[up.ID] = up
}

func (s *fakeAptUpstreamStore) CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase string) (aptupstream.Upstream, error) {
	for _, up := range s.byID {
		if up.TenantID == tenantID && up.Slug == slug {
			return aptupstream.Upstream{}, aptupstream.ErrSlugTaken
		}
	}
	s.nextID++
	up := aptupstream.Upstream{
		ID: "fake-" + strconv.Itoa(s.nextID), TenantID: tenantID, Name: name, Slug: slug, UpstreamBase: upstreamBase,
		CreatedAt: time.Now(),
	}
	s.byID[up.ID] = up
	return up, nil
}

func (s *fakeAptUpstreamStore) GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (aptupstream.Upstream, error) {
	for _, up := range s.byID {
		if up.TenantID == tenantID && up.Slug == slug {
			return up, nil
		}
	}
	return aptupstream.Upstream{}, aptupstream.ErrNotFound
}

func (s *fakeAptUpstreamStore) GetUpstream(ctx context.Context, tenantID, id string) (aptupstream.Upstream, error) {
	up, ok := s.byID[id]
	if !ok || up.TenantID != tenantID {
		return aptupstream.Upstream{}, aptupstream.ErrNotFound
	}
	return up, nil
}

func (s *fakeAptUpstreamStore) ListUpstreams(ctx context.Context, tenantID string, filter aptupstream.ListFilter) (aptupstream.UpstreamPage, error) {
	var page aptupstream.UpstreamPage
	for _, up := range s.byID {
		if up.TenantID == tenantID {
			page.Records = append(page.Records, up)
		}
	}
	return page, nil
}

func (s *fakeAptUpstreamStore) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	n := 0
	for _, up := range s.byID {
		if up.TenantID == tenantID {
			n++
		}
	}
	return n, nil
}

func (s *fakeAptUpstreamStore) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	up, ok := s.byID[id]
	if !ok || up.TenantID != tenantID {
		return aptupstream.ErrNotFound
	}
	delete(s.byID, id)
	return nil
}

func TestAptHandler_MetadataLiveProxied(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if r.URL.Path != "/dists/bookworm/InRelease" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte("Suite: bookworm\nSHA256:\n ..."))
	}))
	defer upstream.Close()

	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: upstream.URL})

	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), nil),
		Usage:        fakeUsageStore{},
		AptUpstreams: upstreams,
	}
	handler := aptHandler(deps)

	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/apt/debian/dists/bookworm/InRelease", nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: "/debian/dists/bookworm/InRelease"}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); body != "Suite: bookworm\nSHA256:\n ..." {
			t.Fatalf("request %d: body = %q — Release/InRelease bytes must pass through unmodified", i, body)
		}
	}

	if upstreamCalls != 2 {
		t.Fatalf("expected Release/InRelease to be live-proxied on every request (never cached), got %d upstream calls", upstreamCalls)
	}
}

func TestAptHandler_ByHashCachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("packages-bytes"))
	}))
	defer upstream.Close()

	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: upstream.URL})

	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), memstore.New()),
		Usage:        fakeUsageStore{},
		AptUpstreams: upstreams,
	}
	handler := aptHandler(deps)

	const path = "dists/bookworm/main/binary-amd64/by-hash/SHA256/deadbeef"
	var lastBody string
	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/apt/debian/"+path, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: "/debian/" + path}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "packages-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}

func TestAptHandler_PoolCachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("deb-bytes"))
	}))
	defer upstream.Close()

	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: upstream.URL})

	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), memstore.New()),
		Usage:        fakeUsageStore{},
		AptUpstreams: upstreams,
	}
	handler := aptHandler(deps)

	const path = "pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb"
	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/apt/debian/"+path, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: "/debian/" + path}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}

func TestAptHandler_UnknownUpstream(t *testing.T) {
	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), nil),
		Usage:        fakeUsageStore{},
		AptUpstreams: newFakeAptUpstreamStore(),
	}
	handler := aptHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/apt/nonexistent/dists/bookworm/InRelease", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/nonexistent/dists/bookworm/InRelease"}}
	withTestPrincipal(c)
	callHandler(c, handler)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAptHandler_RejectsPathTraversal(t *testing.T) {
	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), nil),
		Usage:        fakeUsageStore{},
		AptUpstreams: newFakeAptUpstreamStore(),
	}
	handler := aptHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/apt/debian/../../etc/passwd", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/debian/../../etc/passwd"}}
	withTestPrincipal(c)
	callHandler(c, handler)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAptHandler_RejectsMissingSlugOrPath(t *testing.T) {
	deps := Deps{
		Gateway:      cache.New(registry.NewManager(), nil),
		Usage:        fakeUsageStore{},
		AptUpstreams: newFakeAptUpstreamStore(),
	}
	handler := aptHandler(deps)

	for _, path := range []string{"/debian", "/debian/", "/"} {
		req := httptest.NewRequest(http.MethodGet, "/apt"+path, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: path}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("path %q: status = %d, want 400", path, rec.Code)
		}
	}
}
