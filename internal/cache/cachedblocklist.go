package cache

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// blocklistCacheTTL bounds how long CachedBlocklistChecker trusts a
// cached verdict before calling through to the wrapped checker again —
// matches internal/tenancy.CachedEffectiveSettings's existing 30s
// precedent for the same kind of admin-configured-but-rarely-changing
// data (see the 2026-09-22 performance audit Finding 1). Active
// invalidation (see Invalidate) keeps a manual override change from ever
// actually waiting out this window; this TTL only bounds the automated
// advisory block verdicts, which have no admin write path to hook
// (they're computed by the sweep/compute-on-miss instead — see
// enterprise/advisoryblock's package doc).
const blocklistCacheTTL = 30 * time.Second

const (
	// blocklistStaleTTL bounds how long past its TTL a verdict may still
	// stand in for a lookup that is failing.
	blocklistStaleTTL = 15 * time.Minute
	// blocklistCacheMaxEntries bounds the cache's memory.
	blocklistCacheMaxEntries = 100_000
)

// blocklistCacheEntry is one CachedBlocklistChecker cache row. ecosystem
// and name are stored alongside the verdict (not derivable from the map
// key alone without reparsing it) so Invalidate can match on them
// without depending on registry.Artifact.CacheKey()'s exact string
// shape.
type blocklistCacheEntry struct {
	verdict   policy.Verdict
	ecosystem string
	name      string
	expiresAt time.Time
}

// BlocklistInvalidator lets a write path evict a cached Checker.Check
// verdict immediately, rather than waiting out CachedBlocklistChecker's
// TTL — CachedBlocklistChecker.Invalidate satisfies this structurally.
// Defined here rather than alongside the actual admin write path
// (enterprise/artifactgovernance) because enterprise/ is a private git
// submodule, absent entirely on a plain OSS clone — the OSS-tagged twin
// of whatever wires the invalidator up (cmd/kurra/artifactgovernance_oss.go)
// must be able to reference this type without importing anything
// enterprise-only, and internal/cache is always buildable regardless of
// the enterprise tag.
type BlocklistInvalidator interface {
	Invalidate(tenantID, ecosystem, name string)
}

// CachedBlocklistChecker wraps a BlocklistChecker with a short-TTL,
// per-process in-process cache — see the 2026-09-22 performance audit
// Finding 1: Gateway.checkBlocklist runs inner.Check on every single
// fetch, including cache hits, and a real Postgres-backed BlocklistChecker
// (enterprise/artifactgovernance + enterprise/advisoryblock,
// composed in cmd/kurra) turns that into a multi-hundred-microsecond
// synchronous round trip per request — measured turning a ~770ns cache
// hit into ~1.07ms. Concurrent misses for the same not-yet-cached key
// are coalesced through group (the same singleflightGroup type
// Gateway.inflight/metaGroup already use in this package), so a burst of
// requests for a cold artifact triggers one inner.Check call, not N.
//
// A verdict is cached regardless of its Decision (Allow/Warn/Block
// alike) — same "don't special-case the value" posture
// CachedEffectiveSettings takes. inner.Check errors are never cached —
// a lookup hiccup must not calcify into a wrong answer for the next TTL
// window.
type CachedBlocklistChecker struct {
	inner BlocklistChecker
	group *singleflightGroup

	mu      sync.Mutex
	entries map[string]blocklistCacheEntry
	// gen counts invalidations. A decision computed while one happened may
	// have read what it invalidated, so it is returned but not cached.
	gen       uint64
	nextSweep time.Time
}

// NewCachedBlocklistChecker wraps inner. Panics if inner is nil —
// callers must only construct this over a real checker; wire
// Gateway.Blocklist to nil directly (as every build already does when
// this capability isn't licensed/configured) rather than wrapping a nil
// checker, so Gateway.checkBlocklist's existing "g.Blocklist == nil
// means off" short-circuit keeps working unchanged.
func NewCachedBlocklistChecker(inner BlocklistChecker) *CachedBlocklistChecker {
	if inner == nil {
		panic("cache: NewCachedBlocklistChecker: inner is nil")
	}
	return &CachedBlocklistChecker{inner: inner, group: newSingleflightGroup(), entries: make(map[string]blocklistCacheEntry)}
}

// Check implements BlocklistChecker.
func (c *CachedBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	key := blocklistCacheKey(principal.TenantID, art)

	c.mu.Lock()
	entry, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.verdict, nil
	}

	// context.WithoutCancel(ctx): a singleflight follower's own request
	// context is never even consulted here (doValue hands followers the
	// leader's result directly, see singleflight.go), but the leader's
	// ctx is what inner.Check actually runs under — same reasoning as
	// populate's own context.WithoutCancel use elsewhere in this package:
	// one caller disconnecting shouldn't abort a Blocklist lookup other
	// coalesced callers are waiting on.
	checkCtx := context.WithoutCancel(ctx)
	return singleflightDoValue(ctx, c.group, key, func() (policy.Verdict, error) {
		c.mu.Lock()
		gen := c.gen
		c.mu.Unlock()

		verdict, err := c.inner.Check(checkCtx, principal, art)
		if err != nil {
			// The last verdict still holds while the lookup is down: an
			// outage must not lift a block that was in force a moment ago.
			if stale, ok := c.lastKnown(key); ok {
				slog.WarnContext(ctx, "blocklist lookup failed, using the last known verdict", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
				return stale, nil
			}
			return policy.Verdict{}, err
		}

		now := time.Now()
		c.mu.Lock()
		if c.gen == gen {
			c.sweepLocked(now)
			c.entries[key] = blocklistCacheEntry{verdict: verdict, ecosystem: art.Ecosystem, name: art.Name, expiresAt: now.Add(blocklistCacheTTL)}
		}
		c.mu.Unlock()

		return verdict, nil
	})
}

// lastKnown returns key's verdict if it expired no longer ago than
// blocklistStaleTTL.
func (c *CachedBlocklistChecker) lastKnown(key string) (policy.Verdict, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expiresAt.Add(blocklistStaleTTL)) {
		return policy.Verdict{}, false
	}
	return entry.verdict, true
}

// sweepLocked drops entries too old to be of use and, if the cache is still
// over its size bound, arbitrary others. It scans at most once a minute.
func (c *CachedBlocklistChecker) sweepLocked(now time.Time) {
	if now.Before(c.nextSweep) && len(c.entries) < blocklistCacheMaxEntries {
		return
	}
	c.nextSweep = now.Add(time.Minute)
	for key, entry := range c.entries {
		if now.After(entry.expiresAt.Add(blocklistStaleTTL)) {
			delete(c.entries, key)
		}
	}
	for key := range c.entries {
		if len(c.entries) < blocklistCacheMaxEntries {
			break
		}
		delete(c.entries, key)
	}
}

// Invalidate drops every cached verdict for tenantID+ecosystem+name,
// regardless of which version/path it was cached under — see this
// type's doc. Called from enterprise/artifactgovernance's admin routes
// (via its CacheInvalidator interface, which this method satisfies
// structurally) right after a manual SetOverride/ClearOverride commits,
// so a manual block/unblock takes effect on the very next fetch instead
// of waiting out blocklistCacheTTL. A version-less override
// (setOverrideRequest.Version == "") affects every version's decision,
// and the cache can't know in advance which already-cached versions
// that covers — so this drops every entry matching the (tenant,
// ecosystem, name) triple, not just one exact key. An O(n) scan over the
// whole cache is the right tradeoff here: admin overrides are rare,
// unlike the Check calls this cache exists to speed up.
func (c *CachedBlocklistChecker) Invalidate(tenantID, ecosystem, name string) {
	prefix := tenantID + ":"
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for key, entry := range c.entries {
		if entry.ecosystem == ecosystem && entry.name == name && strings.HasPrefix(key, prefix) {
			delete(c.entries, key)
		}
	}
}

// InvalidateTenant drops every cached verdict for tenantID: a change to its
// settings can change what any package's check concludes.
func (c *CachedBlocklistChecker) InvalidateTenant(tenantID string) {
	prefix := tenantID + ":"
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for key := range c.entries {
		if strings.HasPrefix(key, prefix) {
			delete(c.entries, key)
		}
	}
}

// InvalidateAll drops every cached verdict: an organization's settings changed,
// which every one of its tenants inherits.
func (c *CachedBlocklistChecker) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
}

// blocklistCacheKey mirrors FetchMetadataLive's own key construction
// (cache.go) — tenantID + ":" + art.CacheKey(). CacheKey always folds in
// Path, so this disambiguates npm/pypi versions correctly even though
// art.Version is empty for them on the wire (see registry.Artifact.
// Version's doc) — tenantID+Ecosystem+Name+Version alone would collapse
// every npm version of the same package onto one cache entry.
//
// What a package's own file states (CatalogVersion, CatalogSource) is part of
// the key: the check made once the file has been read is a better-informed one
// than the check made from the request, and must not be answered by it.
func blocklistCacheKey(tenantID string, art registry.Artifact) string {
	key := tenantID + ":" + art.CacheKey()
	if art.CatalogVersion != "" || art.CatalogSource != "" {
		key += "|" + art.CatalogSource + "|" + art.CatalogVersion
	}
	if art.FactsUnreadable {
		key += "|unreadable"
	}
	return key
}

var (
	_ BlocklistChecker     = (*CachedBlocklistChecker)(nil)
	_ BlocklistInvalidator = (*CachedBlocklistChecker)(nil)
)
