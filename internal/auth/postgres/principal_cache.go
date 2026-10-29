package postgres

import (
	"context"
	"encoding/hex"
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

// tombstone fences one token's entry against fills that began before the
// token was invalidated: those read tokenSeq below seq.
type tombstone struct {
	seq   uint64
	until time.Time
}

// principalCache caches verified principals by token hash. Failures are
// never cached: an unknown token is looked up every time, so one minted a
// moment ago works and a guess is never answered from memory.
//
// Invalidation is either global or of one token. Global is an epoch: any
// write that could change a verification bumps it, and an entry filled under
// an older epoch is never served. One token's is a tombstone: its entry is
// deleted, and a fill that began before the tombstone may not store one. The
// epoch and tokenSeq are read before a fill's database reads, so a fill
// racing a write can only store an entry the write has already made dead.
type principalCache struct {
	ttl         time.Duration
	now         func() time.Time
	entries     *shardmap.Map[cachedPrincipal]
	perShardMax int
	flights     singleflight.Group
	epoch       atomic.Uint64
	nextSweep   atomic.Int64 // unix nanoseconds

	// tokenSeq numbers single-token invalidations; tombstones holds each
	// token's latest, by hash, for a TTL.
	tokenSeq   atomic.Uint64
	tombstones *shardmap.Map[tombstone]

	// notify, when set, tells other instances that principals changed. It
	// runs on its own goroutine, coalesced while one is pending.
	notify        atomic.Pointer[func()]
	notifyPending atomic.Bool
	// notifyToken, when set, tells other instances that one token changed,
	// by its hex-encoded hash. Without it they are told everything changed.
	notifyToken atomic.Pointer[func(tokenHash string)]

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
		tombstones:  shardmap.New[tombstone](shardmap.DefaultShards),
	}
}

// get returns key's principal from the cache, or from fill. Concurrent
// misses for one key under one epoch and tokenSeq share a fill; a caller
// arriving after an invalidation never joins a fill that began before it.
func (c *principalCache) get(ctx context.Context, key string, fill func(context.Context) (auth.Principal, *time.Time, error)) (auth.Principal, error) {
	now := c.now()
	epoch := c.epoch.Load()
	seq := c.tokenSeq.Load()
	if e, ok := c.entries.Load(key); ok && e.epoch == epoch && now.Before(e.until) {
		return clonePrincipal(e.principal), nil
	}
	c.sweepIfDue(now)

	fillCtx := context.WithoutCancel(ctx)
	flight := key + "|" + strconv.FormatUint(epoch, 10) + "|" + strconv.FormatUint(seq, 10)
	ch := c.flights.DoChan(flight, func() (any, error) {
		p, expiresAt, err := fill(fillCtx)
		if err != nil {
			return nil, err
		}
		// From now, read before seq: an entry this fill stores never
		// outlives the tombstone that fences it (see invalidateToken).
		until := now.Add(c.ttl)
		if expiresAt != nil && expiresAt.Before(until) {
			until = *expiresAt
		}
		entry := cachedPrincipal{principal: p, epoch: epoch, until: until}
		c.entries.UpdateBounded(key, c.perShardMax, func(old cachedPrincipal, ok bool) (cachedPrincipal, bool) {
			if c.epoch.Load() != epoch {
				return old, ok
			}
			if t, fenced := c.tombstones.Load(key); fenced && t.seq > seq {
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

// invalidateToken makes key's cached principal dead, and keeps a fill that
// began before now from storing it again. The tombstone outlives any such
// fill's entry: the entry's lifetime runs from a clock read taken before
// that fill read tokenSeq, so before seq was taken here and before this
// tombstone's clock read.
func (c *principalCache) invalidateToken(key string) {
	seq := c.tokenSeq.Add(1)
	t := tombstone{seq: seq, until: c.now().Add(c.ttl)}
	if c.tombstones.Len() >= principalCacheMaxEntries {
		now := c.now()
		c.tombstones.DeleteFunc(func(_ string, t tombstone) bool { return !now.Before(t.until) })
		if c.tombstones.Len() >= principalCacheMaxEntries {
			// Too many to fence one by one: a new epoch fences every fill
			// that began before it, so the tombstones before it are moot.
			c.invalidate()
			c.tombstones.DeleteFunc(func(_ string, t tombstone) bool { return t.seq <= seq })
			return
		}
	}
	c.tombstones.Store(key, t)
	c.entries.Delete(key)
}

// changed invalidates and tells the other instances.
func (c *principalCache) changed() {
	c.invalidate()
	c.notifyAll()
}

// changedToken invalidates key's principal and tells the other instances,
// which are told everything changed if no one-token notifier is set.
func (c *principalCache) changedToken(key string) {
	c.invalidateToken(key)
	if fn := c.notifyToken.Load(); fn != nil {
		go (*fn)(hex.EncodeToString([]byte(key)))
		return
	}
	c.notifyAll()
}

// notifyAll tells the other instances that every principal changed.
func (c *principalCache) notifyAll() {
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
	go func() {
		c.entries.DeleteFunc(func(_ string, e cachedPrincipal) bool {
			return e.epoch < epoch || !now.Before(e.until)
		})
		c.tombstones.DeleteFunc(func(_ string, t tombstone) bool { return !now.Before(t.until) })
	}()
}

// clonePrincipal copies p's maps, so no caller can change what another sees.
func clonePrincipal(p auth.Principal) auth.Principal {
	p.TokenPermissions = maps.Clone(p.TokenPermissions)
	p.RegistryIDs = maps.Clone(p.RegistryIDs)
	return p
}
