package cache

import (
	"context"
	"errors"
	"fmt"

	"github.com/kurra-dev/kurra/internal/storage"
)

// ErrBucketNotConfigured is returned by every storage-touching Gateway
// method when Buckets is configured (a real BYOB deployment — see
// storageFor) but tenantID hasn't set up their own bucket yet. No more
// silent fallback to the shared default Storage once BYOB is required at
// the deployment level: a customer expecting their own bucket for
// compliance/isolation reasons must never have their traffic quietly land
// in kurra's shared one just because they forgot a setup step.
var ErrBucketNotConfigured = errors.New("cache: no storage bucket configured for this tenant")

// BucketResolver resolves the storage.Store a tenant should use instead of
// Gateway's shared default Storage — satisfied by internal/bucket.Resolver.
// A narrow seam so internal/cache doesn't need to depend on
// internal/bucket's admin-CRUD Store type, just the one method it actually
// calls — same reasoning as SettingsResolver.
type BucketResolver interface {
	// ResolveStore returns the storage.Store tenantID should use, and
	// whether the tenant has one configured — false (not an error) means
	// "tenantID has no bucket of their own".
	ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error)
}

// storageFor returns the storage.Store tenantID's requests should use.
//
// Nil Buckets (the default) means this deployment doesn't support
// per-tenant buckets at all (KURRA_TENANT_BUCKETS_REQUIRED unset) —
// every tenant uses the shared Storage, unchanged from before
// internal/bucket existed; zero config for a single-tenant self-hosted
// install.
//
// Non-nil Buckets means this deployment requires each tenant to configure
// their own bucket — a resolve miss (ok=false) or a resolve error both
// now fail the request (ErrBucketNotConfigured, or the wrapped resolve
// error) instead of quietly falling back to Storage, which used to be
// possible to mistake for "it's working" when it was actually sharing
// kurra's own bucket with every other tenant on the deployment.
func (g *Gateway) storageFor(ctx context.Context, tenantID string) (storage.Store, error) {
	if g.Buckets == nil {
		return g.Storage, nil
	}
	store, ok, err := g.Buckets.ResolveStore(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("cache: resolve tenant bucket: %w", err)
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
