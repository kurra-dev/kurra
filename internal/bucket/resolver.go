package bucket

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/therealgambo/cachegate/internal/storage"
)

// resolverCacheTTL bounds how stale a tenant's bucket-config lookup can
// be — mirrors internal/api/oci.go's upstreamCache 30s TTL exactly, and
// for the same reason: it's what bounds how quickly a config change made
// on one HA replica is picked up by another, since there's no
// cross-replica invalidation signal.
const resolverCacheTTL = 30 * time.Second

// Resolver implements cache.BucketResolver against Store + ClientCache: it
// looks up tenantID's configured bucket row (cached), then asks
// ClientCache for that tenant's (possibly newly built) Store. A tenant
// with no row resolves ok=false, telling cache.Gateway to fall back to
// its own deployment-default Storage.
type Resolver struct {
	store   Store
	clients *ClientCache

	mu      sync.Mutex
	entries map[string]cachedRow
}

type cachedRow struct {
	bucket    Bucket
	found     bool
	expiresAt time.Time
}

// NewResolver returns a Resolver backed by store and clients.
func NewResolver(store Store, clients *ClientCache) *Resolver {
	return &Resolver{store: store, clients: clients, entries: make(map[string]cachedRow)}
}

// ResolveStore implements cache.BucketResolver.
func (r *Resolver) ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error) {
	b, found := r.getBucket(ctx, tenantID)
	if !found {
		return nil, false, nil
	}
	return r.clients.Get(tenantID, b), true, nil
}

// getBucket never fails: a lookup error falls back to "not found" (use the
// deployment default), not a hard error — same posture as
// cache.Gateway.fetchUpstream's credential-lookup miss — so this has
// nothing to return an error for.
func (r *Resolver) getBucket(ctx context.Context, tenantID string) (Bucket, bool) {
	r.mu.Lock()
	entry, ok := r.entries[tenantID]
	r.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.bucket, entry.found
	}

	b, err := r.store.GetBucket(ctx, tenantID)
	found := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "bucket lookup failed", "tenantID", tenantID, "err", err)
	}

	r.mu.Lock()
	r.entries[tenantID] = cachedRow{bucket: b, found: found, expiresAt: time.Now().Add(resolverCacheTTL)}
	r.mu.Unlock()

	return b, found
}
