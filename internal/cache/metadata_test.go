package cache

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeMetadataAdapter is a fakeAdapter that also implements
// registry.MetadataAdapter, recording the credential/etag it was last
// called with and returning canned responses in order (falling back to a
// fixed 200 once the queue is empty).
type fakeMetadataAdapter struct {
	fakeAdapter

	calls          atomic.Int32
	lastCredential *registry.Credential
	lastETag       string

	mu        sync.Mutex
	responses []registry.MetadataResult
}

func (f *fakeMetadataAdapter) enqueue(r registry.MetadataResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses = append(f.responses, r)
}

func (f *fakeMetadataAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	f.calls.Add(1)
	f.lastCredential = cred
	f.lastETag = etag

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.responses) > 0 {
		r := f.responses[0]
		f.responses = f.responses[1:]
		return r, nil
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(f.body), ETag: `"default-etag"`}, nil
}

var _ registry.MetadataAdapter = (*fakeMetadataAdapter)(nil)

// blockingMetadataAdapter is FetchMetadataLive's analog of blockingAdapter
// — it blocks each FetchMetadata call until release is closed, tracking
// how many calls were in flight concurrently.
type blockingMetadataAdapter struct {
	fakeAdapter
	release chan struct{}

	calls         atomic.Int32
	concurrent    atomic.Int32
	maxConcurrent atomic.Int32
}

func (f *blockingMetadataAdapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, etag string) (registry.MetadataResult, error) {
	f.calls.Add(1)
	cur := f.concurrent.Add(1)
	defer f.concurrent.Add(-1)
	for {
		max := f.maxConcurrent.Load()
		if cur <= max || f.maxConcurrent.CompareAndSwap(max, cur) {
			break
		}
	}
	<-f.release
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(f.body)}, nil
}

var _ registry.MetadataAdapter = (*blockingMetadataAdapter)(nil)

func newTestGatewayForMetadata(t *testing.T) *Gateway {
	t.Helper()
	store := memstore.New()
	reg := registry.NewManager()
	return New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0)) // rate limiting isn't what's under test by default
}

func TestGatewayFetchMetadataLive_NonMetadataAdapterErrors(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &fakeAdapter{name: "npm", body: "x"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}

	_, _, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
	if err == nil {
		t.Fatal("expected an error for an adapter that doesn't implement MetadataAdapter")
	}
}

func TestGatewayFetchMetadataLive_UsesConfiguredCredential(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	creds := newFakeUpstreamCredentials()
	creds.set("t1", "c1", upstreamcred.Resolved{Credential: upstreamcred.Credential{Scheme: "bearer"}, Secret: "npm-token"})
	gw.UpstreamCredentials = creds

	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm", body: `{"name":"left-pad"}`}}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", RegistryID: "r1", UpstreamCredentialID: "c1"}

	statusCode, body, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
	if err != nil {
		t.Fatalf("FetchMetadataLive: %v", err)
	}
	if statusCode != http.StatusOK || string(body) != `{"name":"left-pad"}` {
		t.Fatalf("unexpected result: %d %q", statusCode, body)
	}
	if adapter.lastCredential == nil || adapter.lastCredential.Token != "npm-token" {
		t.Fatalf("expected the configured credential to be attached, got %+v", adapter.lastCredential)
	}
}

func TestGatewayFetchMetadataLive_NoCredentialConfiguredFallsBackToAnonymous(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm", body: `{}`}}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter); err != nil {
		t.Fatalf("FetchMetadataLive: %v", err)
	}
	if adapter.lastCredential != nil {
		t.Fatalf("expected an anonymous fetch, got credential %+v", adapter.lastCredential)
	}
}

// TestGatewayFetchMetadataLive_ConditionalRequest_ReusesCachedBodyOn304
// checks the full revalidation cycle: a first call caches whatever ETag
// upstream sent, a second call sends it back as If-None-Match, and a 304
// response is served from the first call's cached body rather than an
// empty one.
func TestGatewayFetchMetadataLive_ConditionalRequest_ReusesCachedBodyOn304(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}}
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(`{"version":"1.0.0"}`), ETag: `"v1"`})
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true})

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
	principal := auth.Principal{TenantID: "t1"}

	statusCode, body, _, err := gw.FetchMetadataLive(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if statusCode != http.StatusOK || string(body) != `{"version":"1.0.0"}` {
		t.Fatalf("first fetch: unexpected result: %d %q", statusCode, body)
	}
	if adapter.lastETag != "" {
		t.Fatalf("first fetch should have been unconditional, sent If-None-Match %q", adapter.lastETag)
	}

	statusCode, body, _, err = gw.FetchMetadataLive(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if adapter.lastETag != `"v1"` {
		t.Fatalf("second fetch should have sent the cached ETag as If-None-Match, sent %q", adapter.lastETag)
	}
	if statusCode != http.StatusOK {
		t.Fatalf("second fetch: statusCode = %d, want 200 (a 304 should be resolved to the cached body's status)", statusCode)
	}
	if string(body) != `{"version":"1.0.0"}` {
		t.Fatalf("second fetch: expected the cached body to be reused on a 304, got %q", body)
	}
	if adapter.calls.Load() != 2 {
		t.Fatalf("expected exactly 2 upstream calls, got %d", adapter.calls.Load())
	}
}

// TestGatewayFetchMetadataLive_ContentTypePassedThroughAndCachedOn304
// checks that adapter's reported Content-Type is relayed on a fresh fetch
// and survives a 304 revalidation via the cached entry — Maven/Cargo/the
// Go proxy relay whatever upstream actually sent (see MetadataResult's
// doc comment), so this can't be silently dropped the way npm/PyPI's
// hardcoded, caller-known content type would tolerate.
func TestGatewayFetchMetadataLive_ContentTypePassedThroughAndCachedOn304(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "maven"}}
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte("<metadata/>"), ContentType: "text/xml", ETag: `"v1"`})
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true})

	art := registry.Artifact{Ecosystem: "maven", Path: "com/example/lib/maven-metadata.xml"}
	principal := auth.Principal{TenantID: "t1"}

	_, _, contentType, err := gw.FetchMetadataLive(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if contentType != "text/xml" {
		t.Fatalf("first fetch: contentType = %q, want text/xml", contentType)
	}

	_, _, contentType, err = gw.FetchMetadataLive(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if contentType != "text/xml" {
		t.Fatalf("second fetch (304): contentType = %q, want the cached text/xml", contentType)
	}
}

// TestGatewayFetchMetadataLive_NonOKNotCached checks that a non-200
// response never gets cached as if it were a real document — a later
// request must retry unconditionally, not send If-None-Match for an
// error page's (nonexistent) ETag.
func TestGatewayFetchMetadataLive_NonOKNotCached(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}}
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusNotFound, Body: []byte(`{"error":"not found"}`)})

	art := registry.Artifact{Ecosystem: "npm", Name: "does-not-exist"}
	principal := auth.Principal{TenantID: "t1"}

	statusCode, body, _, err := gw.FetchMetadataLive(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("FetchMetadataLive: %v", err)
	}
	if statusCode != http.StatusNotFound || string(body) != `{"error":"not found"}` {
		t.Fatalf("unexpected result: %d %q", statusCode, body)
	}

	if _, _, _, err := gw.FetchMetadataLive(context.Background(), principal, art, adapter); err != nil {
		t.Fatalf("second FetchMetadataLive: %v", err)
	}
	if adapter.lastETag != "" {
		t.Fatalf("a 404 must not be cached — expected an unconditional retry, sent If-None-Match %q", adapter.lastETag)
	}
}

// TestGatewayFetchMetadataLive_TenantsDoNotShareCacheOrCredential checks
// that two tenants requesting the same package name each get their own
// credential attached and their own revalidation state — matching the
// tenancy isolation cache.storageKey already applies to cached artifacts.
func TestGatewayFetchMetadataLive_TenantsDoNotShareCacheOrCredential(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	creds := newFakeUpstreamCredentials()
	creds.set("t1", "c1", upstreamcred.Resolved{Credential: upstreamcred.Credential{Scheme: "bearer"}, Secret: "t1-token"})
	gw.UpstreamCredentials = creds

	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}}
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte("t1-body"), ETag: `"v1"`})
	adapter.enqueue(registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte("t2-body"), ETag: `"v1"`})

	// Each tenant's own mirror: t1's references a credential, t2's none.
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", RegistryID: "r1", UpstreamCredentialID: "c1"}
	artT2 := registry.Artifact{Ecosystem: "npm", Name: "left-pad", RegistryID: "r1"}

	_, body1, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
	if err != nil {
		t.Fatalf("t1 fetch: %v", err)
	}
	if adapter.lastCredential == nil || adapter.lastCredential.Token != "t1-token" {
		t.Fatalf("t1 fetch: expected t1's credential, got %+v", adapter.lastCredential)
	}

	// t2 has no configured credential and no cached ETag for this
	// package, even though t1 just fetched it — must fetch anonymously
	// and unconditionally, not inherit t1's state.
	_, body2, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t2"}, artT2, adapter)
	if err != nil {
		t.Fatalf("t2 fetch: %v", err)
	}
	if adapter.lastCredential != nil {
		t.Fatalf("t2 fetch: expected an anonymous fetch, got credential %+v", adapter.lastCredential)
	}
	if adapter.lastETag != "" {
		t.Fatalf("t2 fetch: expected an unconditional fetch, sent If-None-Match %q", adapter.lastETag)
	}
	if string(body1) != "t1-body" || string(body2) != "t2-body" {
		t.Fatalf("unexpected bodies: t1=%q t2=%q", body1, body2)
	}
}

// TestGatewayFetchMetadataLive_CoalescesConcurrentCalls checks that N
// simultaneous identical requests result in exactly one upstream call, all
// getting the same result back — mirroring
// TestGatewayFetch_CoalescesConcurrentMisses for the storage-miss path.
func TestGatewayFetchMetadataLive_CoalescesConcurrentCalls(t *testing.T) {
	gw := newTestGatewayForMetadata(t)
	adapter := &blockingMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "shared-body"}, release: make(chan struct{})}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
	principal := auth.Principal{TenantID: "t1"}

	const callers = 20
	var wg sync.WaitGroup
	wg.Add(callers)
	results := make([]struct {
		statusCode int
		body       string
		err        error
	}, callers)

	for i := range callers {
		go func(i int) {
			defer wg.Done()
			statusCode, body, _, err := gw.FetchMetadataLive(context.Background(), principal, art, adapter)
			results[i].statusCode = statusCode
			results[i].body = string(body)
			results[i].err = err
		}(i)
	}

	deadline := time.After(2 * time.Second)
	for adapter.concurrent.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for the coalesced fetch to start")
		case <-time.After(time.Millisecond):
		}
	}
	time.Sleep(20 * time.Millisecond) // let the other 19 callers queue behind it
	close(adapter.release)
	wg.Wait()

	if got := adapter.calls.Load(); got != 1 {
		t.Fatalf("FetchMetadata called %d times, want exactly 1", got)
	}
	if got := adapter.maxConcurrent.Load(); got != 1 {
		t.Fatalf("max concurrent upstream fetches was %d, want 1 (coalesced)", got)
	}
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("caller %d: unexpected error: %v", i, r.err)
		}
		if r.statusCode != http.StatusOK || r.body != "shared-body" {
			t.Fatalf("caller %d: unexpected result: %d %q", i, r.statusCode, r.body)
		}
	}
}

// TestGatewayFetchMetadataLive_RateLimitsUpstream checks that a metadata
// fetch shares the same per-upstream rate-limit budget as a tarball fetch
// — distinct packages from "npm" queue behind the same bucket.
func TestGatewayFetchMetadataLive_RateLimitsUpstream(t *testing.T) {
	store := memstore.New()
	reg := registry.NewManager()
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(10, 1)) // burst 1: second call must wait ~1/10s
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "x"}}
	principal := auth.Principal{TenantID: "t1"}

	start := time.Now()
	art1 := registry.Artifact{Ecosystem: "npm", Name: "pkg-a"}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), principal, art1, adapter); err != nil {
		t.Fatalf("fetch 1: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("first (burst) fetch took %v, want near-instant", elapsed)
	}

	art2 := registry.Artifact{Ecosystem: "npm", Name: "pkg-b"}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), principal, art2, adapter); err != nil {
		t.Fatalf("fetch 2: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Fatalf("second (rate-limited) fetch took only %v, want to have waited for a new token", elapsed)
	}
}
