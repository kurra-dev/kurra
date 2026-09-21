package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// fakeBucketResolver is a minimal in-memory BucketResolver for tests.
type fakeBucketResolver struct {
	byTenant map[string]storage.Store
	err      error // if set, ResolveStore always returns this error
}

func newFakeBucketResolver() *fakeBucketResolver {
	return &fakeBucketResolver{byTenant: make(map[string]storage.Store)}
}

func (f *fakeBucketResolver) ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error) {
	if f.err != nil {
		return nil, false, f.err
	}
	store, ok := f.byTenant[tenantID]
	return store, ok, nil
}

var _ BucketResolver = (*fakeBucketResolver)(nil)

// memStore is a minimal in-memory storage.Store + storage.Presigner, for
// exercising Gateway.PresignGet/PresignPut without a real S3 dependency.
// presignedURL is returned verbatim by both Presign methods, tagged with
// the key, so tests can assert which key was actually presigned.
type memStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemStore() *memStore { return &memStore{data: make(map[string][]byte)} }

func (m *memStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	m.data[key] = b
	m.mu.Unlock()
	return int64(len(b)), nil
}

func (m *memStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	m.mu.Lock()
	b, ok := m.data[key]
	m.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memStore) Exists(ctx context.Context, key string) (bool, error) {
	m.mu.Lock()
	_, ok := m.data[key]
	m.mu.Unlock()
	return ok, nil
}

func (m *memStore) Delete(ctx context.Context, key string) error {
	m.mu.Lock()
	delete(m.data, key)
	m.mu.Unlock()
	return nil
}

func (m *memStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return fmt.Sprintf("https://example-bucket.test/get/%s", key), nil
}

func (m *memStore) PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error) {
	return fmt.Sprintf("https://example-bucket.test/put/%s", key), nil
}

var (
	_ storage.Store     = (*memStore)(nil)
	_ storage.Presigner = (*memStore)(nil)
)

func newTestGateway(t *testing.T) *Gateway {
	t.Helper()
	store := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)
	return New(reg, store, WithUpstreamRateLimit(0, 0))
}

func TestGatewayFetch_TenantBucketUsedWhenConfigured(t *testing.T) {
	gw := newTestGateway(t)
	tenantStore := newMemStore()
	resolver := newFakeBucketResolver()
	resolver.byTenant["t1"] = tenantStore
	gw.Buckets = resolver

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, hit, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()
	if hit {
		t.Fatal("expected a miss on first fetch")
	}

	key := storageKey(principal, art)
	if exists, _ := tenantStore.Exists(context.Background(), key); !exists {
		t.Fatal("expected the artifact to land in the tenant's own bucket, not Gateway.Storage")
	}
	if exists, _ := gw.Storage.Exists(context.Background(), key); exists {
		t.Fatal("expected the artifact to NOT land in the deployment-default Storage when a tenant bucket is configured")
	}
}

func TestGatewayFetch_NoBucketConfiguredFailsRatherThanFallingBack(t *testing.T) {
	gw := newTestGateway(t)
	gw.Buckets = newFakeBucketResolver() // configured, but no bucket for this tenant

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, _, err := gw.Fetch(context.Background(), principal, art)
	if !errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("Fetch: got %v, want ErrBucketNotConfigured", err)
	}

	key := storageKey(principal, art)
	if exists, _ := gw.Storage.Exists(context.Background(), key); exists {
		t.Fatal("expected nothing to land in the deployment-default Storage once Buckets is configured — no silent fallback")
	}
}

func TestGatewayFetch_BucketResolveErrorFailsRatherThanFallingBack(t *testing.T) {
	gw := newTestGateway(t)
	resolver := newFakeBucketResolver()
	resolver.err = errors.New("boom")
	gw.Buckets = resolver

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, _, err := gw.Fetch(context.Background(), principal, art)
	if err == nil || errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("Fetch: got %v, want the wrapped resolver error (not ErrBucketNotConfigured — a lookup failure isn't the same as a real 'not configured')", err)
	}

	key := storageKey(principal, art)
	if exists, _ := gw.Storage.Exists(context.Background(), key); exists {
		t.Fatal("expected a resolver error to fail the request rather than falling back to the deployment-default Storage")
	}
}

func TestGatewayPresignGet_ReturnsURLWhenCachedAndPresignerSupported(t *testing.T) {
	gw := newTestGateway(t)
	tenantStore := newMemStore()
	resolver := newFakeBucketResolver()
	resolver.byTenant["t1"] = tenantStore
	gw.Buckets = resolver

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	key := storageKey(principal, art)

	if _, err := tenantStore.Put(context.Background(), key, bytes.NewBufferString("bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	url, ok, err := gw.PresignGet(context.Background(), principal, art, time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true")
	}
	want := "https://example-bucket.test/get/" + key
	if url != want {
		t.Fatalf("got %q, want %q", url, want)
	}
}

func TestGatewayPresignGet_FalseWhenStoreDoesNotPresign(t *testing.T) {
	gw := newTestGateway(t) // Gateway.Storage is memstore — doesn't implement storage.Presigner

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	key := storageKey(principal, art)
	if _, err := gw.Storage.Put(context.Background(), key, bytes.NewBufferString("bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	_, ok, err := gw.PresignGet(context.Background(), principal, art, time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false — memstore doesn't implement storage.Presigner")
	}
}

func TestGatewayPresignGet_FalseWhenNotYetCached(t *testing.T) {
	gw := newTestGateway(t)
	resolver := newFakeBucketResolver()
	resolver.byTenant["t1"] = newMemStore()
	gw.Buckets = resolver

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, ok, err := gw.PresignGet(context.Background(), principal, art, time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false — nothing cached yet, PresignGet must not populate")
	}
}
