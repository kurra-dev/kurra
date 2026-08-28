package cache

import (
	"context"

	"github.com/therealgambo/cachegate/internal/storage"
)

// BucketResolver resolves the storage.Store a tenant should use instead of
// Gateway's shared default Storage — satisfied by internal/bucket.Resolver.
// A narrow seam so internal/cache doesn't need to depend on
// internal/bucket's admin-CRUD Store type, just the one method it actually
// calls — same reasoning as SettingsResolver.
type BucketResolver interface {
	// ResolveStore returns the storage.Store tenantID should use, and
	// whether the tenant has one configured — false (not an error) means
	// "use the default".
	ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error)
}

// storageFor returns the storage.Store tenantID's requests should use:
// Buckets' resolution if configured and successful, Storage otherwise —
// same fallback posture as fetchUpstream's credential-lookup miss. Nil
// Gateway.Buckets (the default) always returns Storage, unchanged from
// before this existed.
func (g *Gateway) storageFor(ctx context.Context, tenantID string) storage.Store {
	if g.Buckets == nil {
		return g.Storage
	}
	store, ok, err := g.Buckets.ResolveStore(ctx, tenantID)
	if err != nil || !ok {
		return g.Storage
	}
	return store
}
