package bucket

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// resolverCacheTTL bounds how stale a tenant's bucket-config lookup can
// be — mirrors internal/api/oci.go's upstreamCache 30s TTL exactly, and
// for the same reason: it's what bounds how quickly a config change made
// on one HA replica is picked up by another, since there's no
// cross-replica invalidation signal.
const resolverCacheTTL = 30 * time.Second

const (
	// lookupRetry is how long a row kept after a failed lookup is served
	// before the next lookup is tried.
	lookupRetry = 5 * time.Second
	// lookupTimeout bounds one lookup, which outlives the request that began
	// it when others are waiting on it too.
	lookupTimeout = 10 * time.Second
)

// Resolver implements cache.BucketResolver against Store + ClientCache: it
// looks up tenantID's configured bucket row (cached), then asks
// ClientCache for that tenant's (possibly newly built) Store. A tenant
// with no row resolves ok=false, telling cache.Gateway there's nothing
// configured — see cache.Gateway.storageFor's own doc on what it does
// with that.
//
// A lookup that fails keeps serving the tenant's last row, if it had one;
// without one, the failure is an error, never "no bucket". Concurrent
// lookups of one tenant share one read.
type Resolver struct {
	store   Store
	clients *ClientCache
	now     func() time.Time

	mu      sync.Mutex
	entries map[string]cachedRow
	flights map[string]*lookup
}

type cachedRow struct {
	bucket    ResolvedBucket
	found     bool
	expiresAt time.Time
}

// lookup is one read of a tenant's row, shared by every caller that asked
// while it ran. Its result fields are set before done is closed.
type lookup struct {
	done chan struct{}
	// stale is set, under Resolver.mu, when an invalidation lands while the
	// read runs: the result is still handed to the callers already waiting,
	// who asked before the change, but it is not cached.
	stale  bool
	bucket ResolvedBucket
	found  bool
	err    error
}

// NewResolver returns a Resolver backed by store and clients.
func NewResolver(store Store, clients *ClientCache) *Resolver {
	return &Resolver{
		store:   store,
		clients: clients,
		now:     time.Now,
		entries: make(map[string]cachedRow),
		flights: make(map[string]*lookup),
	}
}

// ResolveStore implements cache.BucketResolver.
func (r *Resolver) ResolveStore(ctx context.Context, tenantID string) (storage.Store, bool, error) {
	b, found, err := r.getBucket(ctx, tenantID)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	store, err := r.clients.Get(ctx, tenantID, b)
	if err != nil {
		return nil, false, err
	}
	return store, true, nil
}

// Invalidate drops tenantID's cached bucket row, so a change made through
// this replica applies to its next request. Other replicas pick it up
// within resolverCacheTTL.
func (r *Resolver) Invalidate(tenantID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, tenantID)
	if f, ok := r.flights[tenantID]; ok {
		f.stale = true
		delete(r.flights, tenantID)
	}
}

// getBucket returns tenantID's row and whether it has one, from the cache
// while it is fresh, else from a lookup it shares with every concurrent
// caller. A failed lookup returns the last row kept, or the error when there
// is none.
func (r *Resolver) getBucket(ctx context.Context, tenantID string) (ResolvedBucket, bool, error) {
	// The clock is read before the lock so that a hit holds it only for the
	// map read.
	now := r.now()
	r.mu.Lock()
	if entry, ok := r.entries[tenantID]; ok && now.Before(entry.expiresAt) {
		r.mu.Unlock()
		return entry.bucket, entry.found, nil
	}
	f, ok := r.flights[tenantID]
	if !ok {
		f = &lookup{done: make(chan struct{})}
		r.flights[tenantID] = f
		go r.lookup(context.WithoutCancel(ctx), tenantID, f)
	}
	r.mu.Unlock()

	select {
	case <-f.done:
		return f.bucket, f.found, f.err
	case <-ctx.Done():
		return ResolvedBucket{}, false, ctx.Err()
	}
}

func (r *Resolver) lookup(ctx context.Context, tenantID string, f *lookup) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	b, err := r.resolve(ctx, tenantID)

	r.mu.Lock()
	defer r.mu.Unlock()
	defer close(f.done)
	if !f.stale {
		delete(r.flights, tenantID)
	}

	switch {
	case err == nil:
		f.bucket, f.found = b, true
	case errors.Is(err, ErrNotFound):
	default:
		slog.ErrorContext(ctx, "bucket lookup failed", "tenantID", tenantID, "err", err)
		if prev, ok := r.entries[tenantID]; ok && prev.found && !f.stale {
			f.bucket, f.found = prev.bucket, true
			prev.expiresAt = r.now().Add(lookupRetry)
			r.entries[tenantID] = prev
		} else {
			f.err = fmt.Errorf("bucket: look up the tenant's bucket: %w", err)
		}
		return
	}
	if !f.stale {
		r.entries[tenantID] = cachedRow{bucket: f.bucket, found: f.found, expiresAt: r.now().Add(resolverCacheTTL)}
	}
}

// resolve reads the row, turning a panic into an error: the read runs on its
// own goroutine, outside any request's recovery.
func (r *Resolver) resolve(ctx context.Context, tenantID string) (b ResolvedBucket, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("bucket: lookup panicked: %v", p)
		}
	}()
	return r.store.ResolveBucket(ctx, tenantID)
}
