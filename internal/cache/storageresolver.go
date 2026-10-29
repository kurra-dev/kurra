package cache

import (
	"context"
	"errors"
	"fmt"

	"github.com/kurra-dev/kurra/internal/storage"
)

// ErrBucketNotConfigured is returned by every storage-touching Gateway method
// when the tenant has not configured its own bucket. There is no shared store
// to fall back to.
var ErrBucketNotConfigured = errors.New("this tenant has no storage configured; an admin must configure object storage")

// ErrStorageUnavailable wraps a failure to resolve the tenant's storage: its
// configuration could not be read, or no client could be built for it. It
// says nothing about whether the tenant has a bucket.
var ErrStorageUnavailable = errors.New("cache: tenant storage unavailable")

// BucketResolver resolves the storage.Store a tenant uses — satisfied by
// internal/bucket.Resolver, and by internal/storage/storagetest in tests. A
// narrow seam so internal/cache doesn't depend on internal/bucket's admin
// CRUD types.
type BucketResolver interface {
	// ResolveStore returns the storage.Store tenantID should use, and
	// whether the tenant has one configured — false (not an error) means
	// "tenantID has no bucket of their own".
	ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error)
}

// storageFor returns the storage.Store tenantID's requests use: the tenant's
// own bucket. A tenant without one, or a Gateway without a resolver, fails
// with ErrBucketNotConfigured; a failure to resolve it is ErrStorageUnavailable.
func (g *Gateway) storageFor(ctx context.Context, tenantID string) (storage.Store, error) {
	if g.Buckets == nil {
		return nil, ErrBucketNotConfigured
	}
	store, ok, err := g.Buckets.ResolveStore(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorageUnavailable, err)
	}
	if !ok {
		return nil, ErrBucketNotConfigured
	}
	return store, nil
}

// TenantStorage is storageFor for callers outside the request path, such
// as deleting a registry's content.
func (g *Gateway) TenantStorage(ctx context.Context, tenantID string) (storage.Store, error) {
	return g.storageFor(ctx, tenantID)
}

// CanPresign reports whether tenantID's store can mint presigned URLs. A
// tenant without storage is ErrBucketNotConfigured.
func (g *Gateway) CanPresign(ctx context.Context, tenantID string) (bool, error) {
	store, err := g.storageFor(ctx, tenantID)
	if err != nil {
		return false, err
	}
	_, ok := storage.PresignerOf(store)
	return ok, nil
}
