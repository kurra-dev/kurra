package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/scan"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeAdapter counts how many times it's asked to fetch, so tests can
// assert the Gateway actually skips upstream on a cache hit.
type fakeAdapter struct {
	name  string
	body  string
	calls int
}

func (f *fakeAdapter) Name() string { return f.name }

func (f *fakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

// blockingAdapter blocks each Fetch until release is closed, and tracks how
// many calls were in flight concurrently — for exercising Gateway's
// single-flight coalescing under real concurrency.
type blockingAdapter struct {
	name    string
	body    string
	release chan struct{}

	calls         atomic.Int32
	concurrent    atomic.Int32
	maxConcurrent atomic.Int32
}

func (f *blockingAdapter) Name() string { return f.name }

func (f *blockingAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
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
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

// upstreamHostAdapter is a fakeAdapter whose Name() doesn't identify its
// real upstream host — like internal/registry/oci.Adapter, where Name()
// is a shared ecosystem label ("docker"/"helm") across tenants.
type upstreamHostAdapter struct {
	fakeAdapter
	host string
}

func (f *upstreamHostAdapter) UpstreamHost() string { return f.host }

// credentialedFakeAdapter is a fakeAdapter that also implements
// registry.CredentialedAdapter, recording the last credential it was
// asked to fetch with (or nil, if Fetch — the anonymous path — was called
// instead).
type credentialedFakeAdapter struct {
	fakeAdapter
	lastCredential *registry.Credential
}

func (f *credentialedFakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.lastCredential = nil
	return f.fakeAdapter.Fetch(ctx, art)
}

func (f *credentialedFakeAdapter) FetchWithCredential(ctx context.Context, art registry.Artifact, cred registry.Credential) (io.ReadCloser, error) {
	f.lastCredential = &cred
	f.calls++
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

// quotaReportingFakeAdapter is a fakeAdapter that reports headers to
// whatever registry.QuotaObserver it finds in ctx — like
// registry/oci.Adapter — so tests can check Gateway wires the observer
// through without needing a real OCI adapter/HTTP round trip.
type quotaReportingFakeAdapter struct {
	fakeAdapter
	headers http.Header
}

func (f *quotaReportingFakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	if observer, ok := registry.QuotaObserverFromContext(ctx); ok {
		observer.ObserveQuota(f.headers)
	}
	return f.fakeAdapter.Fetch(ctx, art)
}

// fakeCredentialStore is a minimal in-memory credential.Store for tests.
type fakeCredentialStore struct {
	byKey map[[3]string]credential.Resolved
	err   error // if set, every GetCredential fails with it
	gets  int
}

func newFakeCredentialStore() *fakeCredentialStore {
	return &fakeCredentialStore{byKey: make(map[[3]string]credential.Resolved)}
}

func (s *fakeCredentialStore) set(tenantID, ecosystem, upstreamID string, resolved credential.Resolved) {
	s.byKey[[3]string{tenantID, ecosystem, upstreamID}] = resolved
}

func (s *fakeCredentialStore) SetCredential(ctx context.Context, tenantID, ecosystem, upstreamID, scheme, username, secret string) (credential.Credential, error) {
	panic("not used by these tests")
}

func (s *fakeCredentialStore) GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (credential.Resolved, error) {
	s.gets++
	if s.err != nil {
		return credential.Resolved{}, s.err
	}
	resolved, ok := s.byKey[[3]string{tenantID, ecosystem, upstreamID}]
	if !ok {
		return credential.Resolved{}, credential.ErrNotFound
	}
	return resolved, nil
}

func (s *fakeCredentialStore) ListCredentials(ctx context.Context, tenantID string, filter credential.ListFilter) (credential.CredentialPage, error) {
	panic("not used by these tests")
}

func (s *fakeCredentialStore) DeleteCredential(ctx context.Context, tenantID, id string) error {
	panic("not used by these tests")
}

var _ credential.Store = (*fakeCredentialStore)(nil)

// fakeSettingsResolver is a fixed-response SettingsResolver for tests.
type fakeSettingsResolver struct {
	settings map[string]any
	err      error
}

func (f fakeSettingsResolver) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	return f.settings, f.err
}

// fixedScanner always returns the same scan.Report, regardless of content.
type fixedScanner struct {
	report scan.Report
}

func (s fixedScanner) Name() string { return "fixed" }

func (s fixedScanner) Scan(ctx context.Context, r io.Reader) (scan.Report, error) {
	io.Copy(io.Discard, r) // Scanner implementations must fully consume r
	return s.report, nil
}

// slowAdapter serves its body through an io.Pipe in two chunks, the
// second gated behind release — so a direct-mode test can observe partial
// delivery (bytes the client has read so far) before the "upstream"
// finishes sending. A plain strings.Reader would let TeeReader/io.Copy
// drain it in one shot, defeating the point of a streaming test.
type slowAdapter struct {
	name    string
	release chan struct{} // closed to let the second chunk go out
}

func (a *slowAdapter) Name() string { return a.name }

func (a *slowAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	go func() {
		pw.Write([]byte("first-chunk-"))
		<-a.release
		pw.Write([]byte("second-chunk"))
		pw.Close()
	}()
	return pr, nil
}

func TestGatewayFetch_MissThenHit(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, hit, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if hit {
		t.Fatal("expected a cache miss on first fetch")
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "tarball-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected 1 adapter call, got %d", adapter.calls)
	}

	rc, hit, err = gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !hit {
		t.Fatal("expected a cache hit on second fetch")
	}
	body, _ = io.ReadAll(rc)
	rc.Close()
	if string(body) != "tarball-bytes" {
		t.Fatalf("unexpected body on hit: %q", body)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected adapter still called only once, got %d", adapter.calls)
	}
}

func TestGatewayFetch_UnknownEcosystem(t *testing.T) {
	store := memstore.New()

	gw := New(registry.NewManager(), store)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "does-not-exist", Name: "x"}

	if _, _, err := gw.Fetch(context.Background(), principal, art); err == nil {
		t.Fatal("expected an error for an unknown ecosystem")
	}
}

func TestGatewayFetch_TenantsAreIsolated(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, store)

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	if _, hit, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, art); err != nil || hit {
		t.Fatalf("tenant t1 first fetch: hit=%v err=%v", hit, err)
	}
	// A different tenant requesting the same artifact should still be a
	// miss — cached bytes must not leak across tenants.
	if _, hit, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t2"}, art); err != nil || hit {
		t.Fatalf("tenant t2 first fetch: hit=%v err=%v", hit, err)
	}
	if adapter.calls != 2 {
		t.Fatalf("expected 2 adapter calls across tenants, got %d", adapter.calls)
	}
}

// TestGatewayFetch_CoalescesConcurrentMisses is the CI-fleet scenario: N
// simultaneous requests for the same cold artifact must result in exactly
// one upstream fetch, with every caller still getting the artifact back.
func TestGatewayFetch_CoalescesConcurrentMisses(t *testing.T) {
	store := memstore.New()

	adapter := &blockingAdapter{name: "npm", body: "tarball-bytes", release: make(chan struct{})}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0)) // rate limiting isn't what's under test here
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	const callers = 20
	var wg sync.WaitGroup
	wg.Add(callers)
	results := make([]struct {
		body string
		hit  bool
		err  error
	}, callers)

	for i := range callers {
		go func(i int) {
			defer wg.Done()
			rc, hit, err := gw.Fetch(context.Background(), principal, art)
			results[i].hit = hit
			results[i].err = err
			if err == nil {
				b, _ := io.ReadAll(rc)
				rc.Close()
				results[i].body = string(b)
			}
		}(i)
	}

	// Wait until every caller is actually blocked inside (or waiting on)
	// the single in-flight fetch before releasing it, so this exercises
	// real concurrency rather than accidentally-serialized calls.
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
		t.Fatalf("adapter.Fetch called %d times, want exactly 1", got)
	}
	if got := adapter.maxConcurrent.Load(); got != 1 {
		t.Fatalf("max concurrent upstream fetches was %d, want 1 (coalesced)", got)
	}
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("caller %d: unexpected error: %v", i, r.err)
		}
		if r.body != "tarball-bytes" {
			t.Fatalf("caller %d: unexpected body: %q", i, r.body)
		}
	}
}

// TestGatewayFetch_RateLimitsUpstream checks that distinct cold artifacts
// from the same upstream are throttled by WithUpstreamRateLimit, rather
// than each firing off to upstream unbounded.
func TestGatewayFetch_RateLimitsUpstream(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "x"}
	reg := registry.NewManager()
	reg.Register(adapter)

	// 10 tokens/sec, burst 1: the first fetch is immediate, the second
	// (a different artifact, so not coalesced) must wait ~1/10s.
	gw := New(reg, store, WithUpstreamRateLimit(10, 1))
	principal := auth.Principal{TenantID: "t1"}

	start := time.Now()
	art1 := registry.Artifact{Ecosystem: "npm", Name: "pkg-a", Version: "1.0.0", Path: "a.tgz"}
	if _, _, err := gw.Fetch(context.Background(), principal, art1); err != nil {
		t.Fatalf("fetch 1: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("first (burst) fetch took %v, want near-instant", elapsed)
	}

	art2 := registry.Artifact{Ecosystem: "npm", Name: "pkg-b", Version: "1.0.0", Path: "b.tgz"}
	if _, _, err := gw.Fetch(context.Background(), principal, art2); err != nil {
		t.Fatalf("fetch 2: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Fatalf("second (rate-limited) fetch took only %v, want to have waited for a new token", elapsed)
	}

	if adapter.calls != 2 {
		t.Fatalf("expected 2 adapter calls (different artifacts aren't coalesced), got %d", adapter.calls)
	}
}

// TestGatewayFetch_RateLimitsPerUpstreamHost checks that an adapter
// implementing UpstreamHost (like internal/registry/oci.Adapter) is rate
// limited per real upstream host rather than per Name(), which for OCI is
// a shared ecosystem label ("docker"/"helm") across different tenants'
// different real registries.
func TestGatewayFetch_RateLimitsPerUpstreamHost(t *testing.T) {
	store := memstore.New()

	// Same Name() ("docker"), different real upstream hosts — must not
	// share a rate-limit bucket.
	dockerHub := &upstreamHostAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}, host: "registry-1.docker.io"}
	ghcr := &upstreamHostAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}, host: "ghcr.io"}

	gw := New(registry.NewManager(), store, WithUpstreamRateLimit(1, 1)) // 1 tok/sec, burst 1
	principal := auth.Principal{TenantID: "t1"}

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}

	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art, dockerHub); err != nil {
		t.Fatalf("dockerHub fetch: %v", err)
	}

	start := time.Now()
	// A second, distinct principal so this isn't a coalesced/cached call —
	// same artifact identity, different real upstream host and adapter.
	art2 := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest2"}
	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art2, ghcr); err != nil {
		t.Fatalf("ghcr fetch: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("ghcr fetch took %v, want near-instant — it must not share dockerHub's spent bucket", elapsed)
	}
}

// TestGatewayFetch_UsesConfiguredCredential checks that a tenant's
// configured credential is attached to the upstream fetch instead of
// going anonymous, when the adapter supports it.
func TestGatewayFetch_UsesConfiguredCredential(t *testing.T) {
	store := memstore.New()

	adapter := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tarball-bytes"}}
	reg := registry.NewManager()
	reg.Register(adapter)

	creds := newFakeCredentialStore()
	creds.set("t1", "npm", "", credential.Resolved{
		Credential: credential.Credential{Scheme: "bearer", Username: ""},
		Secret:     "npm-secret",
	})

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Credentials = creds
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if adapter.lastCredential == nil {
		t.Fatal("expected FetchWithCredential to be called, but the adapter fetched anonymously")
	}
	if adapter.lastCredential.Scheme != "bearer" || adapter.lastCredential.Token != "npm-secret" {
		t.Fatalf("unexpected credential passed to the adapter: %+v", adapter.lastCredential)
	}
}

// TestGatewayFetch_NoCredentialConfiguredFallsBackToAnonymous checks that
// a tenant with no credential configured for this ecosystem still fetches
// successfully, anonymously — a missing credential must never fail the
// request.
func TestGatewayFetch_NoCredentialConfiguredFallsBackToAnonymous(t *testing.T) {
	store := memstore.New()

	adapter := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tarball-bytes"}}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Credentials = newFakeCredentialStore() // configured, but empty — no credential for this tenant/ecosystem
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()

	if adapter.lastCredential != nil {
		t.Fatalf("expected an anonymous fetch, got credential %+v", adapter.lastCredential)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected 1 adapter call, got %d", adapter.calls)
	}
}

// TestGatewayFetch_CredentialLookupErrorFailsClosed covers that a credential store error must fail the
// fetch with no upstream request, never fall back to anonymous.
func TestGatewayFetch_CredentialLookupErrorFailsClosed(t *testing.T) {
	adapter := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tarball-bytes"}}
	reg := registry.NewManager()
	reg.Register(adapter)

	creds := newFakeCredentialStore()
	creds.err = errors.New("decrypt: cipher: message authentication failed")

	gw := New(reg, memstore.New(), WithUpstreamRateLimit(0, 0))
	gw.Credentials = creds
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.Fetch(context.Background(), principal, art)
	if err == nil {
		rc.Close()
		t.Fatal("Fetch succeeded, want a credential-unavailable error")
	}
	if !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("err = %v, want ErrCredentialUnavailable", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected zero upstream requests, got %d", adapter.calls)
	}
	if creds.gets != 1 {
		t.Fatalf("GetCredential calls = %d, want 1", creds.gets)
	}
}

// TestFetchMetadataLive_CredentialLookupErrorFailsClosed is the live
// metadata path's equivalent of the test above.
func TestFetchMetadataLive_CredentialLookupErrorFailsClosed(t *testing.T) {
	adapter := &fakeMetadataAdapter{fakeAdapter: fakeAdapter{name: "maven", body: "<metadata/>"}}
	creds := newFakeCredentialStore()
	creds.err = errors.New("kms: unavailable")

	gw := New(registry.NewManager(), nil, WithUpstreamRateLimit(0, 0))
	gw.Credentials = creds
	art := registry.Artifact{Ecosystem: "maven", Name: "g:a", Path: "g/a/maven-metadata.xml"}

	_, _, _, err := gw.FetchMetadataLive(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
	if !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("err = %v, want ErrCredentialUnavailable", err)
	}
	if n := adapter.calls.Load(); n != 0 {
		t.Fatalf("expected zero upstream requests, got %d", n)
	}
}

// TestResolveCredential_UnknownSchemeFailsClosed checks a stored credential
// whose scheme registry.ApplyCredential can't attach is an error, not a
// silent anonymous fetch.
func TestResolveCredential_UnknownSchemeFailsClosed(t *testing.T) {
	creds := newFakeCredentialStore()
	creds.set("t1", "npm", "", credential.Resolved{Credential: credential.Credential{Scheme: "digest"}, Secret: "s"})

	gw := New(registry.NewManager(), nil)
	gw.Credentials = creds

	cred, err := gw.ResolveCredential(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm"})
	if !errors.Is(err, ErrCredentialUnavailable) || cred != nil {
		t.Fatalf("ResolveCredential = (%v, %v), want (nil, ErrCredentialUnavailable)", cred, err)
	}
}

// fakeUpstreamCredentials resolves registry credentials by tenant and id.
type fakeUpstreamCredentials struct {
	byKey map[[2]string]upstreamcred.Resolved
	err   error
	gets  int
}

func (s *fakeUpstreamCredentials) Resolve(_ context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	s.gets++
	if s.err != nil {
		return upstreamcred.Resolved{}, s.err
	}
	r, ok := s.byKey[[2]string{tenantID, id}]
	if !ok {
		return upstreamcred.Resolved{}, upstreamcred.ErrNotFound
	}
	return r, nil
}

// TestResolveCredential_RegistryCredential checks a mirror registry's
// referenced credential is resolved for its own tenant, an absent reference is
// anonymous without consulting the per-ecosystem store, and a reference that
// cannot be resolved fails closed.
func TestResolveCredential_RegistryCredential(t *testing.T) {
	ctx := context.Background()
	legacy := newFakeCredentialStore()
	legacy.set("t1", "npm", "reg-1", credential.Resolved{Credential: credential.Credential{Scheme: "bearer"}, Secret: "legacy"})
	up := &fakeUpstreamCredentials{byKey: map[[2]string]upstreamcred.Resolved{
		{"t1", "c1"}: {Credential: upstreamcred.Credential{Scheme: "basic", Username: "bob"}, Secret: "pw"},
		{"t2", "c2"}: {Credential: upstreamcred.Credential{Scheme: "bearer"}, Secret: "other-tenant"},
	}}
	gw := New(registry.NewManager(), nil)
	gw.Credentials = legacy
	gw.UpstreamCredentials = up
	p := auth.Principal{TenantID: "t1"}

	cred, err := gw.ResolveCredential(ctx, p, registry.Artifact{Ecosystem: "npm", RegistryID: "reg-1", UpstreamCredentialID: "c1"})
	if err != nil || cred == nil || cred.Scheme != "basic" || cred.Username != "bob" || cred.Password != "pw" {
		t.Fatalf("ResolveCredential = (%+v, %v), want the basic credential", cred, err)
	}

	legacy.gets = 0
	cred, err = gw.ResolveCredential(ctx, p, registry.Artifact{Ecosystem: "npm", RegistryID: "reg-1"})
	if err != nil || cred != nil {
		t.Fatalf("no credential reference: (%+v, %v), want anonymous", cred, err)
	}
	if legacy.gets != 0 {
		t.Fatal("a registry with no credential consulted the per-ecosystem store")
	}

	// A credential of another tenant is not found, and that fails closed.
	cred, err = gw.ResolveCredential(ctx, p, registry.Artifact{Ecosystem: "npm", RegistryID: "reg-1", UpstreamCredentialID: "c2"})
	if !errors.Is(err, ErrCredentialUnavailable) || cred != nil {
		t.Fatalf("other tenant's credential: (%+v, %v), want ErrCredentialUnavailable", cred, err)
	}

	up.err = errors.New("decrypt failed")
	if _, err = gw.ResolveCredential(ctx, p, registry.Artifact{Ecosystem: "npm", RegistryID: "reg-1", UpstreamCredentialID: "c1"}); !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("store error: %v, want ErrCredentialUnavailable", err)
	}

	gw.UpstreamCredentials = nil
	if _, err = gw.ResolveCredential(ctx, p, registry.Artifact{Ecosystem: "npm", RegistryID: "reg-1", UpstreamCredentialID: "c1"}); !errors.Is(err, ErrCredentialUnavailable) {
		t.Fatalf("no store: %v, want ErrCredentialUnavailable", err)
	}
}

// TestGatewayFetchMetadataLive_KeyIncludesRegistry checks two registries
// asking for the same package never share a cached packument.
func TestGatewayFetchMetadataLive_KeyIncludesRegistry(t *testing.T) {
	gw := New(registry.NewManager(), memstore.New())
	p := auth.Principal{TenantID: "t1"}
	a := &fakeMetadataAdapter{}
	a.body = `{"from":"a"}`

	artA := registry.Artifact{Ecosystem: "npm", Name: "lodash", RegistryID: "reg-a"}
	artB := registry.Artifact{Ecosystem: "npm", Name: "lodash", RegistryID: "reg-b"}
	if _, _, _, err := gw.FetchMetadataLive(context.Background(), p, artA, a); err != nil {
		t.Fatal(err)
	}
	// b's upstream is down: it must not fall back to a's cached copy.
	if _, body, _, err := gw.FetchMetadataLive(context.Background(), p, artB, &downMetadataAdapter{}); err == nil {
		t.Fatalf("registry b was served %q from registry a's cache", body)
	}
	// Registry a's own copy is the one served stale.
	if _, body, _, err := gw.FetchMetadataLive(context.Background(), p, artA, &downMetadataAdapter{}); err != nil || string(body) != `{"from":"a"}` {
		t.Fatalf("registry a stale copy = (%q, %v)", body, err)
	}
}

// downMetadataAdapter is a metadata adapter whose upstream is unreachable.
type downMetadataAdapter struct{ fakeAdapter }

func (*downMetadataAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	return registry.MetadataResult{}, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
}

// TestGatewayFetch_NonCredentialedAdapterAlwaysAnonymous checks that a
// Gateway.Credentials being configured doesn't break adapters that don't
// implement registry.CredentialedAdapter at all.
func TestGatewayFetch_NonCredentialedAdapterAlwaysAnonymous(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "terraform", body: "archive-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	creds := newFakeCredentialStore()
	creds.set("t1", "terraform", "", credential.Resolved{Credential: credential.Credential{Scheme: "bearer"}, Secret: "would-be-ignored"})

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Credentials = creds
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "terraform", Name: "x", Path: "archive"}

	rc, _, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()

	if adapter.calls != 1 {
		t.Fatalf("expected 1 (anonymous) adapter call, got %d", adapter.calls)
	}
}

// TestGatewayFetch_UpstreamIDScopesCacheKeyAndCredential checks that two
// artifacts differing only in UpstreamID (the OCI multi-upstream case)
// get separate cache entries and separate credential lookups.
func TestGatewayFetch_UpstreamIDScopesCacheKeyAndCredential(t *testing.T) {
	store := memstore.New()

	dockerHub := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "dockerhub-bytes"}}
	ghcr := &credentialedFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "ghcr-bytes"}}

	creds := newFakeCredentialStore()
	creds.set("t1", "docker", "upstream-dockerhub", credential.Resolved{Credential: credential.Credential{Scheme: "basic", Username: "u1"}, Secret: "s1"})
	creds.set("t1", "docker", "upstream-ghcr", credential.Resolved{Credential: credential.Credential{Scheme: "basic", Username: "u2"}, Secret: "s2"})

	gw := New(registry.NewManager(), store, WithUpstreamRateLimit(0, 0))
	gw.Credentials = creds
	principal := auth.Principal{TenantID: "t1"}

	artHub := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest", UpstreamID: "upstream-dockerhub"}
	artGhcr := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest", UpstreamID: "upstream-ghcr"}

	rc1, _, err := gw.FetchWithAdapter(context.Background(), principal, artHub, dockerHub)
	if err != nil {
		t.Fatalf("dockerHub fetch: %v", err)
	}
	body1, _ := io.ReadAll(rc1)
	rc1.Close()

	rc2, _, err := gw.FetchWithAdapter(context.Background(), principal, artGhcr, ghcr)
	if err != nil {
		t.Fatalf("ghcr fetch: %v", err)
	}
	body2, _ := io.ReadAll(rc2)
	rc2.Close()

	// Distinct storage entries despite an identical repo path — the
	// UpstreamID folded into the cache key kept them apart.
	if string(body1) != "dockerhub-bytes" || string(body2) != "ghcr-bytes" {
		t.Fatalf("expected separate cache entries per upstream, got %q and %q", body1, body2)
	}

	if dockerHub.lastCredential == nil || dockerHub.lastCredential.Username != "u1" || dockerHub.lastCredential.Password != "s1" {
		t.Fatalf("unexpected credential for dockerHub upstream: %+v", dockerHub.lastCredential)
	}
	if ghcr.lastCredential == nil || ghcr.lastCredential.Username != "u2" || ghcr.lastCredential.Password != "s2" {
		t.Fatalf("unexpected credential for ghcr upstream: %+v", ghcr.lastCredential)
	}
}

// TestGatewayFetch_ModeResolvedFromSettings checks that FetchWithMode
// consults Gateway.Settings to pick a mode, while Fetch (the original,
// unconditional entry point) ignores it entirely.
func TestGatewayFetch_ModeResolvedFromSettings(t *testing.T) {
	store := memstore.New()

	adapter := &slowAdapter{name: "npm", release: make(chan struct{})}
	close(adapter.release) // don't actually exercise streaming here, just which path ran
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Settings = fakeSettingsResolver{settings: map[string]any{"fetch_mode": "direct"}}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, hit, err := gw.FetchWithMode(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("FetchWithMode: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if hit || string(body) != "first-chunk-second-chunk" {
		t.Fatalf("unexpected result: hit=%v body=%q", hit, body)
	}

	// Give the direct-mode background Put a moment to land, then confirm
	// it's actually in storage (not just streamed to the client).
	for range 100 {
		if exists, _ := store.Exists(context.Background(), "t1/npm/left-pad/1.0.0/left-pad-1.0.0.tgz"); exists {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if exists, _ := store.Exists(context.Background(), "t1/npm/left-pad/1.0.0/left-pad-1.0.0.tgz"); !exists {
		t.Fatal("expected the direct-mode fetch to still populate storage in the background")
	}
}

// TestGatewayFetch_DirectModeStreamsBeforeStorageCompletes checks the
// actual point of direct mode: the caller can read bytes as they arrive,
// before the upstream response — and so the background storage write —
// has finished.
func TestGatewayFetch_DirectModeStreamsBeforeStorageCompletes(t *testing.T) {
	store := memstore.New()

	adapter := &slowAdapter{name: "npm", release: make(chan struct{})}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatalf("fetchMode: %v", err)
	}
	defer rc.Close()

	buf := make([]byte, len("first-chunk-"))
	if _, err := io.ReadFull(rc, buf); err != nil {
		t.Fatalf("read first chunk: %v", err)
	}
	if string(buf) != "first-chunk-" {
		t.Fatalf("unexpected first chunk: %q", buf)
	}

	// The upstream hasn't sent the second chunk yet, so storage can't
	// possibly hold the complete artifact — the whole point of streaming.
	key := "t1/npm/left-pad/1.0.0/left-pad-1.0.0.tgz"
	if exists, _ := store.Exists(context.Background(), key); exists {
		t.Fatal("expected storage to not yet have the complete artifact")
	}

	close(adapter.release)
	rest, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if string(rest) != "second-chunk" {
		t.Fatalf("unexpected remainder: %q", rest)
	}
}

// TestGatewayFetch_DirectModeAbortDoesNotCacheTruncatedArtifact checks
// that closing the returned reader before it's fully consumed (a client
// disconnect) never leaves a truncated entry that a later Fetch would
// serve as if it were the complete artifact.
func TestGatewayFetch_DirectModeAbortDoesNotCacheTruncatedArtifact(t *testing.T) {
	store := memstore.New()

	adapter := &slowAdapter{name: "npm", release: make(chan struct{})}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatalf("fetchMode: %v", err)
	}

	buf := make([]byte, len("first-chunk-"))
	if _, err := io.ReadFull(rc, buf); err != nil {
		t.Fatalf("read first chunk: %v", err)
	}
	rc.Close() // abort before the second chunk ever arrives
	close(adapter.release)

	key := "t1/npm/left-pad/1.0.0/left-pad-1.0.0.tgz"
	deadline := time.After(2 * time.Second)
	for {
		if exists, _ := store.Exists(context.Background(), key); !exists {
			break // never landed, or was cleaned up — either is correct
		}
		select {
		case <-deadline:
			t.Fatal("a truncated entry is still present in storage after an aborted direct-mode fetch")
		case <-time.After(time.Millisecond):
		}
	}

	// A subsequent Fetch must be a real (successful) miss, not a hit
	// serving whatever partial bytes leaked through.
	adapter2 := &fakeAdapter{name: "npm", body: "full-artifact"}
	reg2 := registry.NewManager()
	reg2.Register(adapter2)
	gw2 := New(reg2, store, WithUpstreamRateLimit(0, 0))
	rc2, hit, err := gw2.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("follow-up Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc2)
	rc2.Close()
	if hit {
		t.Fatal("expected a miss, not a hit on truncated/leftover data")
	}
	if string(body) != "full-artifact" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestGatewayFetch_ScanPolicyGate_Allows checks that a clean scan result
// still serves the artifact normally.
func TestGatewayFetch_ScanPolicyGate_Allows(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "clean-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Scanner = fixedScanner{report: scan.Report{}}
	gw.Policy = policy.SeverityThreshold{MaxSeverity: scan.SeverityMedium}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "clean-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestGatewayFetch_ScanPolicyGate_Blocks checks that a policy verdict
// other than Allow prevents the artifact from being served, and doesn't
// leave it cached for a later request either.
func TestGatewayFetch_ScanPolicyGate_Blocks(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "malicious-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Scanner = fixedScanner{report: scan.Report{Findings: []scan.Finding{
		{Source: "vuln-db", Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"},
	}}}
	gw.Policy = policy.SeverityThreshold{MaxSeverity: scan.SeverityMedium}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, _, err := gw.Fetch(context.Background(), principal, art)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected an ErrArtifactBlocked, got %v", err)
	}
	if blocked.Verdict.Decision != policy.Block {
		t.Fatalf("unexpected decision: %v", blocked.Verdict.Decision)
	}

	key := storageKey(principal, art)
	if exists, _ := store.Exists(context.Background(), key); exists {
		t.Fatal("expected the blocked artifact to not be left in storage")
	}
}

// TestGatewayFetch_DirectModeIgnoresPolicyGate checks that FetchModeDirect
// never consults Scanner/Policy — the documented tradeoff of that mode.
func TestGatewayFetch_DirectModeIgnoresPolicyGate(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "would-be-blocked"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Scanner = fixedScanner{report: scan.Report{Findings: []scan.Finding{
		{Severity: scan.SeverityCritical},
	}}}
	gw.Policy = policy.SeverityThreshold{MaxSeverity: scan.SeverityMedium}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatalf("expected no error — direct mode must not be gated, got %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "would-be-blocked" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// --- Gateway.Blocklist (manual denylist/isolate + automated advisory-
// quarantine gate) --------------------------------------------------
//
// fakeBlocklistChecker mirrors fakeReputationChecker below — a fixed
// policy.Verdict/error regardless of the artifact asked about, enough to
// drive checkBlocklist through each branch with no real
// artifactgovernance/advisoryquarantine store involved.
type fakeBlocklistChecker struct {
	verdict policy.Verdict
	err     error
}

func (f fakeBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return f.verdict, f.err
}

// TestGatewayFetch_BlocklistBlocked_NeverCallsUpstream is checkBlocklist's
// core safety property on a cache_first-mode miss (populate): a
// Quarantine or Block verdict must stop the request before adapter.Fetch
// is ever invoked — an isolated/denylisted package must never reach
// upstream at all, let alone be served.
func TestGatewayFetch_BlocklistBlocked_NeverCallsUpstream(t *testing.T) {
	for _, decision := range []policy.Decision{policy.Quarantine, policy.Block} {
		t.Run(decision.String(), func(t *testing.T) {
			store := memstore.New()

			adapter := &fakeAdapter{name: "npm", body: "should-never-be-fetched"}
			reg := registry.NewManager()
			reg.Register(adapter)

			gw := New(reg, store, WithUpstreamRateLimit(0, 0))
			gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{Decision: decision, Reasons: []string{"synthetic test verdict"}}}
			principal := auth.Principal{TenantID: "t1"}
			art := registry.Artifact{Ecosystem: "npm", Name: "isolated-pkg", Version: "1.0.0", Path: "isolated-pkg-1.0.0.tgz"}

			_, _, err := gw.Fetch(context.Background(), principal, art)
			var blocked *ErrArtifactBlocked
			if !errors.As(err, &blocked) {
				t.Fatalf("expected an ErrArtifactBlocked, got %v", err)
			}
			if adapter.calls != 0 {
				t.Fatalf("expected adapter never called, got %d calls", adapter.calls)
			}

			key := storageKey(principal, art)
			if exists, _ := store.Exists(context.Background(), key); exists {
				t.Fatal("expected the blocked artifact to not be left in storage")
			}
		})
	}
}

// TestGatewayFetch_BlocklistBlocked_BlocksAnAlreadyCachedHitToo checks the
// hit-path half of checkBlocklist (fetchMode's hit branch): an artifact
// that was cached before it was isolated/denylisted must stop being
// served, not silently continue serving stale cached bytes forever.
func TestGatewayFetch_BlocklistBlocked_BlocksAnAlreadyCachedHitToo(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "cached-before-isolated"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "later-isolated-pkg", Version: "1.0.0", Path: "later-isolated-pkg-1.0.0.tgz"}

	// Populate the cache while Blocklist is still nil (unconfigured) —
	// simulating an artifact that was cached before an admin isolated it.
	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("initial populate: %v", err)
	}

	// Now isolate it and confirm the cached hit is refused, not silently
	// served straight out of storage.
	gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Quarantine, Reasons: []string{"synthetic test verdict"}}}
	_, _, err := gw.Fetch(context.Background(), principal, art)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected an ErrArtifactBlocked on the now-isolated cached hit, got %v", err)
	}
}

// TestGatewayFetch_DirectModeBlocklistGated is the regression test for
// the bug fetchDirect's doc comment now documents: an isolated/
// denylisted/quarantined artifact must not stream straight through to
// the caller just because a tenant's fetch_mode is "direct". Unlike
// Scanner/Policy (deliberately skipped in direct mode — see
// TestGatewayFetch_DirectModeIgnoresPolicyGate — because that gate needs
// the full artifact bytes before it can decide), Blocklist is a
// name/version lookup with no such excuse, and fetchMode's hit branch/
// populate already enforce it — fetchDirect must too.
func TestGatewayFetch_DirectModeBlocklistGated(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "npm", body: "should-never-be-fetched"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Blocklist = fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Quarantine, Reasons: []string{"synthetic test verdict"}}}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "isolated-pkg", Version: "1.0.0", Path: "isolated-pkg-1.0.0.tgz"}

	_, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected an ErrArtifactBlocked from a direct-mode miss, got %v", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected adapter never called for an isolated artifact, got %d calls", adapter.calls)
	}

	key := storageKey(principal, art)
	if exists, _ := store.Exists(context.Background(), key); exists {
		t.Fatal("expected the blocked artifact to not be left in storage")
	}
}

// --- Gateway.Reputation (typo-squat/name-abuse detection gate) --------
//
// Every test below uses fakeReputationChecker/fakeAdapter instead of a
// real detection engine or a real upstream registry — that's the whole
// point: these tests exist specifically so kurra's typo-squat handling
// can be exercised (including a "this name is Malicious" case) without
// ever making a real network call to npm/PyPI/etc., which is the only
// way to be certain a test never actually downloads a real, possibly
// still-live malicious package. See the typosquatting design's "Licensing"
// section for where the real engine (enterprise/typosquat) lives — none
// of it is imported here, on purpose: this package's own tests only need
// to prove the *gate*, not the detection heuristics themselves (those
// have their own offline, network-free tests in enterprise/typosquat).

// fakeReputationChecker returns a fixed policy.Verdict/error regardless
// of the artifact asked about — enough to drive checkReputation/
// CheckReputation through each branch without any real detection logic.
type fakeReputationChecker struct {
	verdict policy.Verdict
	err     error
}

func (f fakeReputationChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return f.verdict, f.err
}

// TestGatewayFetch_ReputationBlocked_NeverCallsUpstream is the core
// safety property this gate exists for: a Block verdict must stop the
// request before adapter.Fetch is ever invoked. If this test passed with
// adapter.calls > 0, that would mean kurra had actually reached out to
// register a real HTTP request for a name it had already judged
// malicious — exactly what must never happen.
func TestGatewayFetch_ReputationBlocked_NeverCallsUpstream(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "pypi", body: "should-never-be-fetched"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"synthetic test verdict"}}}
	principal := auth.Principal{TenantID: "t1"}
	// A deliberately fake, non-existent name — this test would still be
	// safe even against a real name (Block never reaches upstream
	// either way), but there's no reason to use one.
	art := registry.Artifact{Ecosystem: "pypi", Name: "totally-fake-test-package-xyz123", Version: "1.0.0", Path: "x-1.0.0.tar.gz"}

	_, _, err := gw.Fetch(context.Background(), principal, art)
	var blocked *ErrReputationBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected an ErrReputationBlocked, got %v", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected adapter never called, got %d calls", adapter.calls)
	}

	key := storageKey(principal, art)
	if exists, _ := store.Exists(context.Background(), key); exists {
		t.Fatal("expected the blocked artifact to not be left in storage")
	}
}

// TestGatewayFetch_ReputationBlocked_BlocksAnAlreadyCachedHitToo checks
// the hit-path half of checkReputation (fetchMode's hit branch) — an
// artifact that was cached before Reputation flagged it must stop being
// served, the same "quarantine already-cached content" property
// checkBlocklist has.
func TestGatewayFetch_ReputationBlocked_BlocksAnAlreadyCachedHitToo(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "pypi", body: "cached-before-flagged"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "pypi", Name: "totally-fake-test-package-xyz123", Version: "1.0.0", Path: "x-1.0.0.tar.gz"}

	// Populate the cache while Reputation is still nil (unconfigured) —
	// simulating an artifact that was cached before this feature ever
	// flagged it.
	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("initial populate: %v", err)
	}

	// Now "detect" it as malicious and confirm the cached hit is refused,
	// not silently served.
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"synthetic test verdict"}}}
	_, _, err := gw.Fetch(context.Background(), principal, art)
	var blocked *ErrReputationBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected an ErrReputationBlocked on the now-flagged cached hit, got %v", err)
	}
}

// TestGatewayFetch_ReputationSuspicious_StillFetches checks that a
// Quarantine ("Suspicious") verdict is not fatal at this layer — only
// internal/api's checkReputationGate turns Quarantine into a warning
// header; Gateway.checkReputation only ever treats Block as fatal. See
// the typosquatting design's "Suspicious survives the existing
// Quarantine==Block posture" section.
func TestGatewayFetch_ReputationSuspicious_StillFetches(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "pypi", body: "suspicious-but-served"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Quarantine, Reasons: []string{"synthetic test verdict"}}}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "pypi", Name: "totally-fake-test-package-xyz123", Version: "1.0.0", Path: "x-1.0.0.tar.gz"}

	rc, _, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("expected Quarantine not to block at this layer, got %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "suspicious-but-served" {
		t.Fatalf("unexpected body: %q", body)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected exactly 1 adapter call, got %d", adapter.calls)
	}
}

// TestGatewayFetch_ReputationCheckErrors_FailsSecure checks the
// deliberate deviation from this file's usual fail-open posture: a
// Reputation.Check error must block the request, not let it through. See
// the typosquatting design's "Fail-secure is a deliberate deviation" section.
func TestGatewayFetch_ReputationCheckErrors_FailsSecure(t *testing.T) {
	store := memstore.New()

	adapter := &fakeAdapter{name: "pypi", body: "should-never-be-fetched"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Reputation = fakeReputationChecker{err: errors.New("detection engine unavailable")}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "pypi", Name: "totally-fake-test-package-xyz123", Version: "1.0.0", Path: "x-1.0.0.tar.gz"}

	_, _, err := gw.Fetch(context.Background(), principal, art)
	var blocked *ErrReputationBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("expected a Check error to fail secure as ErrReputationBlocked, got %v", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("expected adapter never called, got %d calls", adapter.calls)
	}
}

// --- Gateway.Quota (D6/D7) --------------------------------------------

func dockerHubHeaders(remaining int, window time.Duration) http.Header {
	h := make(http.Header)
	windowSecs := strconv.Itoa(int(window.Seconds()))
	h.Set("RateLimit-Limit", "100;w="+windowSecs)
	h.Set("RateLimit-Remaining", strconv.Itoa(remaining)+";w="+windowSecs)
	return h
}

func TestGatewayFetch_QuotaNilByDefaultIsANoOp(t *testing.T) {
	store := memstore.New()
	adapter := &quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}, headers: dockerHubHeaders(50, time.Hour)}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0)) // Quota left nil — the default
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}

	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("Fetch with Gateway.Quota unset: %v, want no error and no panic", err)
	}
}

// memQuota is a minimal in-test UpstreamQuota. Real header parsing (Docker
// Hub's, or any other upstream's) is enterprise-only — see
// the architecture doc's "Extending kurra" section and
// enterprise/quota's own tests for that — so these tests seed
// pre-computed UpstreamQuotaSnapshot values directly instead of
// exercising a parser; Observe is never asserted on here.
type memQuota struct {
	mu      sync.Mutex
	entries map[string]UpstreamQuotaSnapshot
}

func newMemQuota() *memQuota {
	return &memQuota{entries: make(map[string]UpstreamQuotaSnapshot)}
}

func (m *memQuota) set(key string, snap UpstreamQuotaSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = snap
}

func (m *memQuota) Check(_ context.Context, key string) (UpstreamQuotaSnapshot, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap, ok := m.entries[key]
	return snap, ok, nil
}

func (m *memQuota) Observe(context.Context, string, http.Header) {}

func TestGatewayFetch_QuotaExhaustedShortCircuitsBeforeUpstream(t *testing.T) {
	store := memstore.New()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	quotaStore := newMemQuota()
	gw.Quota = quotaStore
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}

	key := quotaKey("t1", "registry-1.docker.io")
	quotaStore.set(key, UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	_, _, err := gw.Fetch(context.Background(), principal, art)
	var quotaErr *ErrUpstreamQuotaExhausted
	if !errors.As(err, &quotaErr) {
		t.Fatalf("Fetch error = %v, want *ErrUpstreamQuotaExhausted", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("adapter.calls = %d, want 0 — an already-known-exhausted quota must short-circuit before ever calling upstream", adapter.calls)
	}
}

func TestGatewayFetch_QuotaNotYetExhaustedDoesNotBlock(t *testing.T) {
	store := memstore.New()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	quotaStore := newMemQuota()
	gw.Quota = quotaStore
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}

	key := quotaKey("t1", "registry-1.docker.io")
	// Not exhausted: must not block even though a snapshot is on record.
	quotaStore.set(key, UpstreamQuotaSnapshot{Exhausted: false, Remaining: 5, ResetAt: time.Now().Add(time.Hour)})

	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("Fetch: %v, want no error — quota not yet exhausted", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("adapter.calls = %d, want 1", adapter.calls)
	}
}

func TestGatewayFetch_QuotaKeyedPerTenant(t *testing.T) {
	store := memstore.New()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	quotaStore := newMemQuota()
	gw.Quota = quotaStore
	quotaStore.set(quotaKey("tenant-a", "registry-1.docker.io"), UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}
	// tenant-a is exhausted...
	_, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "tenant-a"}, art)
	var quotaErr *ErrUpstreamQuotaExhausted
	if !errors.As(err, &quotaErr) {
		t.Fatalf("tenant-a Fetch error = %v, want *ErrUpstreamQuotaExhausted", err)
	}
	// ...but tenant-b, sharing the same upstream, has its own budget.
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "tenant-b"}, art); err != nil {
		t.Fatalf("tenant-b Fetch: %v, want no error — must not share tenant-a's exhausted quota", err)
	}
}

// upstreamHostQuotaAdapter combines upstreamHoster (so Gateway keys quota
// by real upstream host, not the shared "docker" ecosystem label) with
// quota reporting, matching registry/oci.Adapter's actual shape.
type upstreamHostQuotaAdapter struct {
	quotaReportingFakeAdapter
	host string
}

func (f *upstreamHostQuotaAdapter) UpstreamHost() string { return f.host }

// --- Gateway.QuotaDistributed / entitlement.FeatureDistributedRuntime --

// fakeQuotaEntitlement is a minimal entitlement.Checker for exercising
// fetchUpstream's QuotaDistributed dispatch.
type fakeQuotaEntitlement struct {
	licensed bool
	err      error
}

func (f *fakeQuotaEntitlement) LimitsFor(ctx context.Context, organizationID string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

func (f *fakeQuotaEntitlement) HasFeature(ctx context.Context, organizationID string, feature entitlement.Feature) (bool, error) {
	return f.licensed, f.err
}

func newQuotaDispatchGateway(t *testing.T) (*Gateway, *upstreamHostQuotaAdapter, *memQuota, *memQuota) {
	t.Helper()
	store := memstore.New()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	local, distributed := newMemQuota(), newMemQuota()
	gw.Quota = local
	gw.QuotaDistributed = distributed
	return gw, adapter, local, distributed
}

func TestGatewayFetch_LicensedOrgUsesDistributedQuota(t *testing.T) {
	gw, _, _, distributed := newQuotaDispatchGateway(t)
	gw.Entitlement = &fakeQuotaEntitlement{licensed: true}
	key := quotaKey("t1", "registry-1.docker.io")
	distributed.set(key, UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}
	_, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "org-licensed"}, art)
	var quotaErr *ErrUpstreamQuotaExhausted
	if !errors.As(err, &quotaErr) {
		t.Fatalf("Fetch error = %v, want *ErrUpstreamQuotaExhausted — a licensed org must be checked against the distributed quota", err)
	}
}

func TestGatewayFetch_UnlicensedOrgUsesLocalQuota(t *testing.T) {
	gw, adapter, _, distributed := newQuotaDispatchGateway(t)
	gw.Entitlement = &fakeQuotaEntitlement{licensed: false}
	key := quotaKey("t1", "registry-1.docker.io")
	distributed.set(key, UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)}) // must NOT be consulted

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "org-unlicensed"}, art); err != nil {
		t.Fatalf("Fetch: %v, want no error — an unlicensed org must fall back to the (unexhausted) local quota, never the distributed one", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("adapter.calls = %d, want 1", adapter.calls)
	}
}

func TestGatewayFetch_QuotaEntitlementLookupErrorFallsBackToLocal(t *testing.T) {
	gw, adapter, _, distributed := newQuotaDispatchGateway(t)
	gw.Entitlement = &fakeQuotaEntitlement{err: errors.New("entitlement store unavailable")}
	key := quotaKey("t1", "registry-1.docker.io")
	distributed.set(key, UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)}) // must NOT be consulted

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "org1"}, art); err != nil {
		t.Fatalf("Fetch: %v, want no error — an entitlement lookup error must fall back to the local quota, never fail the request", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("adapter.calls = %d, want 1", adapter.calls)
	}
}

// TestGatewayFetch_NoDistributedQuotaConfigured confirms a deployment
// with no Valkey configured (QuotaDistributed nil) behaves exactly as it
// did before this dispatch existed, regardless of what Entitlement
// reports.
func TestGatewayFetch_NoDistributedQuotaConfigured(t *testing.T) {
	store := memstore.New()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithUpstreamRateLimit(0, 0))
	gw.Quota = newMemQuota() // never exhausted
	gw.Entitlement = &fakeQuotaEntitlement{licensed: true}

	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Version: "latest", Path: "manifests/latest"}
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "org-licensed"}, art); err != nil {
		t.Fatalf("Fetch: %v, want no error", err)
	}
}

// fakeCounters is a minimal telemetry.Counters double — just enough to
// confirm Gateway calls MarkEcosystemActive, not a full implementation.
type fakeCounters struct {
	marked []string
}

func (f *fakeCounters) MarkEcosystemActive(ecosystem string) { f.marked = append(f.marked, ecosystem) }
func (f *fakeCounters) MarkFeatureUsed(string)               {}
func (f *fakeCounters) Snapshot() ([]string, []string)       { return nil, nil }
func (f *fakeCounters) Reset()                               {}

func TestGatewayFetch_MarksEcosystemActive(t *testing.T) {
	store := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	counters := &fakeCounters{}
	gw := New(reg, store)
	gw.Counters = counters

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, art); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if len(counters.marked) != 1 || counters.marked[0] != "npm" {
		t.Fatalf("expected MarkEcosystemActive(\"npm\") to be called once, got %v", counters.marked)
	}
}

func TestGatewayFetch_NilCountersIsSafeNoOp(t *testing.T) {
	store := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store) // Counters left nil, the default
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, art); err != nil {
		t.Fatalf("Fetch with nil Counters: %v, want no error", err)
	}
}
