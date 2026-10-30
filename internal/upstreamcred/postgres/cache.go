package postgres

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

// Resolve cache defaults. Other instances see an edit, rotation or delete
// within the TTL; the instance that makes it sees it at once.
const (
	DefaultResolveTTL     = 10 * time.Second
	DefaultResolveEntries = 4096
)

// resolveLoadTimeout bounds a shared load, which outlives the caller that
// started it.
const resolveLoadTimeout = 5 * time.Second

// Option tunes New.
type Option func(*Store)

// WithResolveTTL sets how long a resolved row is cached. Zero or negative
// disables caching.
func WithResolveTTL(d time.Duration) Option { return func(s *Store) { s.resolved.ttl = d } }

// WithResolveMaxEntries bounds the cache size.
func WithResolveMaxEntries(n int) Option { return func(s *Store) { s.resolved.max = n } }

// resolveCache holds the rows Resolve reads, secret still sealed: a hit
// decrypts again, so no plaintext is kept.
type resolveCache struct {
	ttl time.Duration
	max int
	now func() time.Time

	flights singleflight.Group

	mu      sync.Mutex
	entries map[string]resolveEntry
	// epoch counts invalidations. A row loaded while one happened is not
	// cached, and a load started after one never joins a load started
	// before it. Written under mu.
	epoch atomic.Uint64
}

type resolveEntry struct {
	row     dbCredential
	expires time.Time
}

type resolveLoader func(ctx context.Context, tenantID, id string) (dbCredential, error)

func newResolveCache() resolveCache {
	return resolveCache{ttl: DefaultResolveTTL, max: DefaultResolveEntries, now: time.Now, entries: map[string]resolveEntry{}}
}

func resolveKey(tenantID, id string) string { return tenantID + "\x00" + id }

// get returns the cached row or loads it, one load per key at a time.
// Errors are never cached. A caller whose ctx ends stops waiting; the load
// runs on for the others.
func (c *resolveCache) get(ctx context.Context, tenantID, id string, load resolveLoader) (dbCredential, error) {
	if c.ttl <= 0 {
		return load(ctx, tenantID, id)
	}
	key := resolveKey(tenantID, id)
	epoch := c.epoch.Load()
	if row, ok := c.cached(key); ok {
		return row.detached(), nil
	}
	ch := c.flights.DoChan(key+"\x00"+strconv.FormatUint(epoch, 10), func() (any, error) {
		// A caller that missed just before the last load stored its row.
		if row, ok := c.cached(key); ok {
			return row, nil
		}
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resolveLoadTimeout)
		defer cancel()
		row, err := load(lctx, tenantID, id)
		if err != nil {
			return nil, err
		}
		c.put(key, row, epoch)
		return row, nil
	})
	select {
	case <-ctx.Done():
		return dbCredential{}, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return dbCredential{}, res.Err
		}
		return res.Val.(dbCredential).detached(), nil
	}
}

func (c *resolveCache) cached(key string) (dbCredential, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return dbCredential{}, false
	}
	if !c.now().Before(e.expires) {
		delete(c.entries, key)
		return dbCredential{}, false
	}
	return e.row, true
}

// put caches row under key, unless an invalidation happened since epoch was
// read before it was loaded: the row may be from before the change.
func (c *resolveCache) put(key string, row dbCredential, epoch uint64) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch.Load() != epoch {
		return
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.max {
		now := c.now()
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
		// Still full of live entries: drop an arbitrary one.
		for k := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = resolveEntry{row: row, expires: c.now().Add(c.ttl)}
}

// invalidate drops every cached row of the tenant. Not just the one id: the
// same uuid can be spelled more than one way, and edits are rare.
func (c *resolveCache) invalidate(tenantID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch.Add(1)
	for k, e := range c.entries {
		if e.row.TenantID == tenantID {
			delete(c.entries, k)
		}
	}
}

func (c *resolveCache) invalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch.Add(1)
	clear(c.entries)
}

// InvalidateResolved drops the tenant's cached rows on this instance, for an
// edit made on another.
func (s *Store) InvalidateResolved(tenantID string) { s.resolved.invalidate(tenantID) }

// InvalidateAllResolved drops every cached row on this instance.
func (s *Store) InvalidateAllResolved() { s.resolved.invalidateAll() }

func (c *resolveCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// detached copies what a caller could change in place, so callers never
// share the cached row's slices.
func (c dbCredential) detached() dbCredential {
	c.AllowedUpstreams = slices.Clone(c.AllowedUpstreams)
	if c.LastUsedAt != nil {
		t := *c.LastUsedAt
		c.LastUsedAt = &t
	}
	return c
}
