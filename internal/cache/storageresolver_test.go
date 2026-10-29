package cache

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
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

// newTestGateway returns a Gateway with no bucket resolver; tests set
// Buckets themselves.
func newTestGateway(t *testing.T) *Gateway {
	t.Helper()
	return New(nil, WithUpstreamRateLimit(0, 0))
}

func TestGatewayFetch_TenantBucketUsedWhenConfigured(t *testing.T) {
	gw := newTestGateway(t)
	perTenant := storagetest.NewPerTenant()
	gw.Buckets = perTenant

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, hit, err := gw.FetchWithAdapter(context.Background(), principal, art, &fakeAdapter{name: "npm", body: "tarball-bytes"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()
	if hit {
		t.Fatal("expected a miss on first fetch")
	}

	key := storageKey(principal, art)
	if exists, _ := perTenant.For("t1").Exists(context.Background(), key); !exists {
		t.Fatal("expected the artifact to land in the tenant's own bucket")
	}
	if exists, _ := perTenant.For("t2").Exists(context.Background(), key); exists {
		t.Fatal("expected another tenant's bucket to stay empty")
	}
}

func TestGatewayFetch_NoBucketConfiguredFails(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	cases := []struct {
		name     string
		resolver BucketResolver
	}{
		{"no resolver at all", nil},
		{"a resolver with no bucket for the tenant", storagetest.None{}},
		{"a resolver that only knows other tenants", newFakeBucketResolver()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := newTestGateway(t)
			gw.Buckets = tc.resolver

			_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, &fakeAdapter{name: "npm", body: "tarball-bytes"})
			if !errors.Is(err, ErrBucketNotConfigured) {
				t.Fatalf("Fetch: got %v, want ErrBucketNotConfigured", err)
			}
		})
	}
}

func TestGatewayFetch_BucketResolveErrorFails(t *testing.T) {
	gw := newTestGateway(t)
	resolver := newFakeBucketResolver()
	resolver.err = errors.New("boom")
	gw.Buckets = resolver

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, &fakeAdapter{name: "npm", body: "tarball-bytes"})
	if err == nil || errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("Fetch: got %v, want the wrapped resolver error (not ErrBucketNotConfigured — a lookup failure isn't the same as a real 'not configured')", err)
	}
	if !errors.Is(err, ErrStorageUnavailable) || !errors.Is(err, resolver.err) {
		t.Fatalf("Fetch: got %v, want ErrStorageUnavailable wrapping the resolver's error", err)
	}
}

func TestGatewayPresignGet_ReturnsURLWhenCachedAndPresignerSupported(t *testing.T) {
	gw := newTestGateway(t)
	tenantStore := storagetest.NewPresignStore()
	gw.Buckets = storagetest.Shared{Store: tenantStore}

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	key := storageKey(principal, art)

	if _, err := tenantStore.Put(context.Background(), key, bytes.NewBufferString("bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	opts := storage.PresignOptions{TTL: time.Minute, ResponseContentType: "application/gzip"}
	hit, ok, err := gw.PresignGet(context.Background(), principal, art, opts)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true")
	}
	if hit.URL != storagetest.URLFor(key) {
		t.Fatalf("URL = %q, want %q", hit.URL, storagetest.URLFor(key))
	}
	if hit.Key != key || hit.Size != int64(len("bytes")) {
		t.Fatalf("hit = %+v, want key %q and size %d", hit, key, len("bytes"))
	}
	calls := tenantStore.Presigns()
	if len(calls) != 1 || calls[0].Key != key || calls[0].Opts != opts {
		t.Fatalf("presign calls = %+v, want one for %q with %+v", calls, key, opts)
	}
}

func TestGatewayPresignGet_FalseWhenStoreDoesNotPresign(t *testing.T) {
	gw := newTestGateway(t)
	store := memstore.New() // doesn't implement storage.Presigner
	gw.Buckets = storagetest.Shared{Store: store}

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	key := storageKey(principal, art)
	if _, err := store.Put(context.Background(), key, bytes.NewBufferString("bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	_, ok, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false — memstore doesn't implement storage.Presigner")
	}
}

func TestGatewayPresignGet_FalseWhenNotYetCached(t *testing.T) {
	gw := newTestGateway(t)
	presigner := storagetest.NewPresignStore()
	gw.Buckets = storagetest.Shared{Store: presigner}

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	_, ok, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false — nothing cached yet, PresignGet must not populate")
	}
	if n := presigner.Len(); n != 0 {
		t.Fatalf("PresignGet populated %d objects, want none", n)
	}
	if calls := presigner.Presigns(); len(calls) != 0 {
		t.Fatalf("presigned %d URLs for an object that isn't cached", len(calls))
	}
}

func TestGatewayPresignGet_NoBucketConfigured(t *testing.T) {
	gw := newTestGateway(t)
	gw.Buckets = storagetest.None{}

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	if _, _, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{}); !errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("PresignGet: got %v, want ErrBucketNotConfigured", err)
	}
	if _, _, err := gw.StatHit(context.Background(), principal, art, nil); !errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("StatHit: got %v, want ErrBucketNotConfigured", err)
	}
	if _, err := gw.CanPresign(context.Background(), "t1"); !errors.Is(err, ErrBucketNotConfigured) {
		t.Fatalf("CanPresign: got %v, want ErrBucketNotConfigured", err)
	}
}

// PresignGet runs the same governance gates a fetch does, so a blocked
// artifact is never handed a URL.
func TestGatewayPresignGet_RunsGovernance(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	block := policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}

	cases := []struct {
		name  string
		setup func(gw *Gateway)
		check func(t *testing.T, err error)
	}{
		{
			"blocklist",
			func(gw *Gateway) { gw.Blocklist = fakeBlocklistChecker{verdict: block} },
			func(t *testing.T, err error) {
				var blocked *ErrArtifactBlocked
				if !errors.As(err, &blocked) {
					t.Fatalf("err = %v, want *ErrArtifactBlocked", err)
				}
			},
		},
		{
			"reputation",
			func(gw *Gateway) { gw.Reputation = fakeReputationChecker{verdict: block} },
			func(t *testing.T, err error) {
				var blocked *ErrReputationBlocked
				if !errors.As(err, &blocked) {
					t.Fatalf("err = %v, want *ErrReputationBlocked", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := newTestGateway(t)
			store := storagetest.NewPresignStore()
			gw.Buckets = storagetest.Shared{Store: store}
			if _, err := store.Put(context.Background(), storageKey(principal, art), bytes.NewBufferString("bytes")); err != nil {
				t.Fatalf("Put: %v", err)
			}
			tc.setup(gw)

			hit, ok, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{TTL: time.Minute})
			tc.check(t, err)
			if ok || hit.URL != "" {
				t.Fatalf("PresignGet returned a URL for a blocked artifact: %+v", hit)
			}
			if calls := store.Presigns(); len(calls) != 0 {
				t.Fatalf("presigned %d URLs for a blocked artifact", len(calls))
			}
			if _, _, err := gw.StatHit(context.Background(), principal, art, nil); err == nil {
				t.Fatal("StatHit answered a blocked artifact")
			}
		})
	}
}

func TestGatewayStatHit(t *testing.T) {
	gw := newTestGateway(t)
	store := memstore.New()
	gw.Buckets = storagetest.Shared{Store: store}

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	if _, found, err := gw.StatHit(context.Background(), principal, art, nil); err != nil || found {
		t.Fatalf("StatHit on a miss = found %v, err %v, want a clean miss", found, err)
	}
	if _, err := store.Put(context.Background(), storageKey(principal, art), bytes.NewBufferString("bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	size, found, err := gw.StatHit(context.Background(), principal, art, nil)
	if err != nil || !found || size != int64(len("bytes")) {
		t.Fatalf("StatHit = (%d, %v, %v), want (%d, true, nil)", size, found, err, len("bytes"))
	}
}

func TestGatewayCanPresign(t *testing.T) {
	gw := newTestGateway(t)

	gw.Buckets = storagetest.Shared{Store: storagetest.NewPresignStore()}
	if ok, err := gw.CanPresign(context.Background(), "t1"); err != nil || !ok {
		t.Fatalf("CanPresign on a presigning store = (%v, %v), want (true, nil)", ok, err)
	}
	gw.Buckets = storagetest.Shared{Store: memstore.New()}
	if ok, err := gw.CanPresign(context.Background(), "t1"); err != nil || ok {
		t.Fatalf("CanPresign on a plain store = (%v, %v), want (false, nil)", ok, err)
	}
}
