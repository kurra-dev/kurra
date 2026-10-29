package postgres

import (
	"context"
	"maps"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/shardmap"
)

const (
	// principalCacheTTL bounds how long a verified token is trusted without
	// reading it again. A write through this process invalidates at once
	// (see writeWatcher); a write through another process waits this out
	// unless it is told through NotifyPrincipalChanges.
	principalCacheTTL = 10 * time.Second
	// principalCacheMaxEntries bounds the cache's memory. Only tokens that
	// verified are cached, so its size follows the live tokens in use.
	principalCacheMaxEntries = 10_000
	// principalCacheSweepInterval is how often dead entries are removed.
	principalCacheSweepInterval = time.Minute
)

// cachedPrincipal is a verified token's principal, valid while the cache's
// epoch is still epoch and the clock is before until.
type cachedPrincipal struct {
	principal auth.Principal
	epoch     uint64
	until     time.Time
}

// principalCache caches verified principals by token hash. Failures are
// never cached: an unknown token is looked up every time, so one minted a
// moment ago works and a guess is never answered from memory.
//
// Invalidation is a single epoch: any write that could change a verification
// bumps it, and an entry filled under an older epoch is never served. The
// epoch is read before a fill's database reads, so a fill racing a write can
// only store an entry the write has already made dead.
type principalCache struct {
	ttl         time.Duration
	now         func() time.Time
	entries     *shardmap.Map[cachedPrincipal]
	perShardMax int
	flights     singleflight.Group
	epoch       atomic.Uint64
	nextSweep   atomic.Int64 // unix nanoseconds

	// notify, when set, tells other instances that principals changed. It
	// runs on its own goroutine, coalesced while one is pending.
	notify        atomic.Pointer[func()]
	notifyPending atomic.Bool

	// txSeq numbers transactions as they begin; lastWriteTx is txSeq as it
	// stood at the latest identity write. A transaction that began at or
	// before it may hold that write, so its commit invalidates.
	txSeq       atomic.Uint64
	lastWriteTx atomic.Uint64
}

func newPrincipalCache() *principalCache {
	return &principalCache{
		ttl:         principalCacheTTL,
		now:         time.Now,
		entries:     shardmap.New[cachedPrincipal](shardmap.DefaultShards),
		perShardMax: max((principalCacheMaxEntries+shardmap.DefaultShards-1)/shardmap.DefaultShards, 1),
	}
}

// get returns key's principal from the cache, or from fill. Concurrent
// misses for one key under one epoch share a fill; a caller arriving after
// an invalidation never joins a fill that began before it.
func (c *principalCache) get(ctx context.Context, key string, fill func(context.Context) (auth.Principal, *time.Time, error)) (auth.Principal, error) {
	now := c.now()
	epoch := c.epoch.Load()
	if e, ok := c.entries.Load(key); ok && e.epoch == epoch && now.Before(e.until) {
		return clonePrincipal(e.principal), nil
	}
	c.sweepIfDue(now)

	fillCtx := context.WithoutCancel(ctx)
	ch := c.flights.DoChan(key+"|"+strconv.FormatUint(epoch, 10), func() (any, error) {
		start := c.now()
		p, expiresAt, err := fill(fillCtx)
		if err != nil {
			return nil, err
		}
		until := start.Add(c.ttl)
		if expiresAt != nil && expiresAt.Before(until) {
			until = *expiresAt
		}
		entry := cachedPrincipal{principal: p, epoch: epoch, until: until}
		c.entries.UpdateBounded(key, c.perShardMax, func(old cachedPrincipal, ok bool) (cachedPrincipal, bool) {
			if c.epoch.Load() != epoch {
				return old, ok
			}
			return entry, true
		})
		return p, nil
	})
	select {
	case <-ctx.Done():
		return auth.Principal{}, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return auth.Principal{}, res.Err
		}
		return clonePrincipal(res.Val.(auth.Principal)), nil
	}
}

// invalidate makes every cached principal dead.
func (c *principalCache) invalidate() { c.epoch.Add(1) }

// changed invalidates and tells the other instances.
func (c *principalCache) changed() {
	c.invalidate()
	fn := c.notify.Load()
	if fn == nil || !c.notifyPending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		// Cleared before notifying, so a change after this point starts
		// another notification rather than relying on this one.
		c.notifyPending.Store(false)
		(*fn)()
	}()
}

// sweepIfDue removes dead entries at most once a sweep interval, off the
// request path.
func (c *principalCache) sweepIfDue(now time.Time) {
	next := c.nextSweep.Load()
	if now.UnixNano() < next || !c.nextSweep.CompareAndSwap(next, now.Add(principalCacheSweepInterval).UnixNano()) {
		return
	}
	epoch := c.epoch.Load()
	go c.entries.DeleteFunc(func(_ string, e cachedPrincipal) bool {
		return e.epoch < epoch || !now.Before(e.until)
	})
}

// clonePrincipal copies p's maps, so no caller can change what another sees.
func clonePrincipal(p auth.Principal) auth.Principal {
	p.TokenPermissions = maps.Clone(p.TokenPermissions)
	p.RegistryIDs = maps.Clone(p.RegistryIDs)
	return p
}
