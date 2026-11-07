package cache

import (
	"context"
	"hash/maphash"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/shardmap"
)

// blocklistCacheTTL bounds how long CachedBlocklistChecker trusts a
// cached verdict before calling through to the wrapped checker again —
// matches internal/tenancy.CachedEffectiveSettings's existing 30s
// precedent for the same kind of admin-configured-but-rarely-changing
// data. Active invalidation (see Invalidate) keeps a manual override
// change from ever actually waiting out this window; this TTL only bounds
// the automated advisory block verdicts, which have no admin write path to
// hook (they're computed by the sweep/compute-on-miss instead — see
// enterprise/advisoryblock's package doc).
const blocklistCacheTTL = 30 * time.Second

const (
	// blocklistStaleBlockTTL bounds how long past its TTL a Block may still
	// stand in for a lookup that is failing. Only a Block is kept this way:
	// they are rare, and an outage must not lift one. An Allow or Warn is
	// never used in place of an answer.
	blocklistStaleBlockTTL = 24 * time.Hour
	// defaultBlocklistCacheMaxEntries bounds the cache's memory.
	defaultBlocklistCacheMaxEntries = 100_000
	// blocklistListingMaxEntries bounds the listings cached (CheckVersions).
	blocklistListingMaxEntries = 10_000
	// blocklistSweepInterval is how often expired entries are removed.
	blocklistSweepInterval = time.Minute
)

// blocklistCacheEntry is one CachedBlocklistChecker cache row. The tenant,
// ecosystem and name are stored alongside the verdict (not derivable from the
// map key without reparsing it) so Invalidate can match on them without
// depending on registry.Artifact.CacheKey()'s exact string shape.
type blocklistCacheEntry struct {
	verdict   policy.Verdict
	tenantID  string
	ecosystem string
	name      string
	expiresAt time.Time
}

// blocklistListingEntry is one listing's CheckVersions answer, keyed and
// invalidated like a blocklistCacheEntry.
type blocklistListingEntry struct {
	verdicts  map[string]policy.Verdict
	tenantID  string
	ecosystem string
	name      string
	expiresAt time.Time
}

// blocklistEcosystemEntry is one tenant and ecosystem's HostedBlocks answer.
// There is one per tenant and ecosystem, so they need no bound of their own.
type blocklistEcosystemEntry struct {
	blocks    HostedBlocks
	tenantID  string
	ecosystem string
	expiresAt time.Time
}

// BlocklistInvalidator lets a write path evict a cached Checker.Check
// verdict immediately, rather than waiting out CachedBlocklistChecker's
// TTL — CachedBlocklistChecker.Invalidate satisfies this structurally.
// Defined here rather than alongside the actual admin write path
// (enterprise/artifactgovernance) because enterprise/ is a private git
// submodule, absent entirely on a plain OSS clone — the open-source core
// must be able to reference this type without importing anything
// enterprise-only.
type BlocklistInvalidator interface {
	Invalidate(tenantID, ecosystem, name string)
}

// CachedBlocklistChecker wraps a BlocklistChecker with a short-TTL,
// per-process in-process cache. Gateway.checkBlocklist runs inner.Check on
// every single fetch, including cache hits, and a real Postgres-backed
// BlocklistChecker turns that into a multi-hundred-microsecond synchronous
// round trip per request — measured turning a ~770ns cache hit into ~1.07ms.
// Concurrent misses for the same not-yet-cached key are coalesced through
// group, so a burst of requests for a cold artifact triggers one inner.Check
// call, not N.
//
// A verdict is cached regardless of its Decision (Allow/Warn/Block
// alike). inner.Check errors are never cached — a lookup hiccup must not
// calcify into a wrong answer for the next TTL window. While the lookup is
// failing, the last Block is still enforced; an earlier Allow or Warn is not
// used, so the caller sees the error and applies the tenant's posture.
//
// The entries are held in a sharded map: every request reads it, so one lock
// over the whole cache would serialize them all, and a sweep or an
// invalidation would stop them for as long as it walks the cache.
type CachedBlocklistChecker struct {
	inner BlocklistChecker
	group *singleflightGroup

	entries     *shardmap.Map[blocklistCacheEntry]
	perShardMax int
	// listings are CheckVersions answers, bounded per shard by
	// perShardListings.
	listings         *shardmap.Map[blocklistListingEntry]
	perShardListings int
	// ecosystems are HostedBlocks answers.
	ecosystems *shardmap.Map[blocklistEcosystemEntry]
	// gen counts invalidations. A decision computed while one happened may
	// have read what it invalidated, so it is returned but not cached.
	gen       atomic.Uint64
	nextSweep atomic.Int64 // unix nanoseconds
}

// BlocklistCacheOption configures a CachedBlocklistChecker.
type BlocklistCacheOption func(*CachedBlocklistChecker)

// WithBlocklistCacheMaxEntries bounds how many verdicts the cache holds. The
// bound is applied per shard, so it is approximate to within a shard.
func WithBlocklistCacheMaxEntries(n int) BlocklistCacheOption {
	return func(c *CachedBlocklistChecker) {
		c.perShardMax = max((n+shardmap.DefaultShards-1)/shardmap.DefaultShards, 1)
	}
}

// NewCachedBlocklistChecker wraps inner. Panics if inner is nil —
// callers must only construct this over a real checker; wire
// Gateway.Blocklist to nil directly (as every build already does when
// this capability isn't licensed/configured) rather than wrapping a nil
// checker, so Gateway.checkBlocklist's existing "g.Blocklist == nil
// means off" short-circuit keeps working unchanged.
func NewCachedBlocklistChecker(inner BlocklistChecker, opts ...BlocklistCacheOption) *CachedBlocklistChecker {
	if inner == nil {
		panic("cache: NewCachedBlocklistChecker: inner is nil")
	}
	c := &CachedBlocklistChecker{
		inner:            inner,
		group:            newSingleflightGroup(),
		entries:          shardmap.New[blocklistCacheEntry](shardmap.DefaultShards),
		listings:         shardmap.New[blocklistListingEntry](shardmap.DefaultShards),
		perShardListings: max(blocklistListingMaxEntries/shardmap.DefaultShards, 1),
		ecosystems:       shardmap.New[blocklistEcosystemEntry](shardmap.DefaultShards),
	}
	WithBlocklistCacheMaxEntries(defaultBlocklistCacheMaxEntries)(c)
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// size is the number of cached verdicts, for tests.
func (c *CachedBlocklistChecker) size() int { return c.entries.Len() }

// Check implements BlocklistChecker.
func (c *CachedBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	key := blocklistCacheKey(principal.TenantID, art)

	now := time.Now()
	if entry, ok := c.entries.Load(key); ok && now.Before(entry.expiresAt) {
		return entry.verdict, nil
	}
	c.sweepIfDue(now)

	// The lookup runs on the group's context, which keeps ctx's values but not
	// its cancellation: one caller disconnecting shouldn't abort a Blocklist
	// lookup other coalesced callers are waiting on.
	return singleflightDoValue(ctx, c.group, key, func(checkCtx context.Context) (policy.Verdict, error) {
		gen := c.gen.Load()

		verdict, err := c.inner.Check(checkCtx, principal, art)
		if err != nil {
			// An outage must not lift a block that was in force a moment
			// ago. Nothing weaker stands in: the caller applies the
			// tenant's posture to the error.
			if stale, ok := c.lastBlock(key); ok {
				slog.WarnContext(ctx, "blocklist lookup failed, keeping the last known block", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
				return stale, nil
			}
			return policy.Verdict{}, err
		}

		entry := blocklistCacheEntry{
			verdict: verdict, tenantID: principal.TenantID, ecosystem: overrideEcosystem(art.Ecosystem, art.Hosted), name: art.Name,
			expiresAt: time.Now().Add(blocklistCacheTTL),
		}
		// The generation is checked inside the shard's lock, so an
		// invalidation that lands between the lookup and the store either
		// bumps the generation first (the verdict is not stored) or deletes
		// the entry after (it is removed): a stale verdict cannot be put back.
		c.entries.UpdateBounded(key, c.perShardMax, func(old blocklistCacheEntry, ok bool) (blocklistCacheEntry, bool) {
			if c.gen.Load() != gen {
				return old, ok
			}
			return entry, true
		})
		return verdict, nil
	})
}

// CheckVersions implements BlocklistVersionsChecker. The answer for one
// package's listed versions is cached like a verdict, and dropped by the same
// invalidations, so a listing reflects a block as soon as a download would; a
// publish changes the versions listed and so is a new entry. Concurrent misses
// for the same listing share one lookup. Errors are not cached, and a listing
// has no stale fallback: it is served unmarked while the download gate still
// refuses.
func (c *CachedBlocklistChecker) CheckVersions(ctx context.Context, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	key := blocklistVersionsKey(principal.TenantID, art, versions)
	now := time.Now()
	if entry, ok := c.listings.Load(key); ok && now.Before(entry.expiresAt) {
		return entry.verdicts, nil
	}
	c.sweepIfDue(now)
	return singleflightDoValue(ctx, c.group, key, func(checkCtx context.Context) (map[string]policy.Verdict, error) {
		gen := c.gen.Load()
		var verdicts map[string]policy.Verdict
		var err error
		if batch, ok := c.inner.(BlocklistVersionsChecker); ok {
			verdicts, err = batch.CheckVersions(checkCtx, principal, art, versions)
		} else {
			// Each version through Check, and its cache.
			verdicts, err = checkEachVersion(checkCtx, c, principal, art, versions)
		}
		if err != nil {
			return nil, err
		}
		entry := blocklistListingEntry{
			verdicts: verdicts, tenantID: principal.TenantID, ecosystem: overrideEcosystem(art.Ecosystem, art.Hosted), name: art.Name,
			expiresAt: time.Now().Add(blocklistCacheTTL),
		}
		c.listings.UpdateBounded(key, c.perShardListings, func(old blocklistListingEntry, ok bool) (blocklistListingEntry, bool) {
			if c.gen.Load() != gen {
				return old, ok
			}
			return entry, true
		})
		return verdicts, nil
	})
}

// overrideEcosystem is the ecosystem the overrides of a hosted (hosted) or a
// mirrored package are written under, and so what an invalidation names: a
// hosted package and the mirrors' package of the same name are overridden
// apart.
func overrideEcosystem(ecosystem string, hosted bool) string {
	if hosted {
		return catalog.HostedEcosystem(ecosystem)
	}
	return ecosystem
}

// listingSeed seeds the digest of a listing's versions, which never leaves the
// process.
var listingSeed = maphash.MakeSeed()

// HostedBlocks implements BlocklistEcosystemChecker when the inner checker
// does. An answer is cached for the tenant and ecosystem like a verdict, and
// dropped by an invalidation of any package of that ecosystem, so a
// registry-wide document reflects a block as soon as a download would.
func (c *CachedBlocklistChecker) HostedBlocks(ctx context.Context, principal auth.Principal, ecosystem string, hosted bool) (HostedBlocks, error) {
	inner, ok := c.inner.(BlocklistEcosystemChecker)
	if !ok {
		return nil, nil
	}
	stored := overrideEcosystem(ecosystem, hosted)
	key := "ecosystem\x00" + principal.TenantID + "\x00" + stored
	now := time.Now()
	if entry, ok := c.ecosystems.Load(key); ok && now.Before(entry.expiresAt) {
		return entry.blocks, nil
	}
	c.sweepIfDue(now)
	return singleflightDoValue(ctx, c.group, key, func(checkCtx context.Context) (HostedBlocks, error) {
		gen := c.gen.Load()
		blocks, err := inner.HostedBlocks(checkCtx, principal, ecosystem, hosted)
		if err != nil {
			return nil, err
		}
		entry := blocklistEcosystemEntry{blocks: blocks, tenantID: principal.TenantID, ecosystem: stored, expiresAt: time.Now().Add(blocklistCacheTTL)}
		c.ecosystems.Update(key, func(old blocklistEcosystemEntry, ok bool) (blocklistEcosystemEntry, bool) {
			if c.gen.Load() != gen {
				return old, ok
			}
			return entry, true
		})
		return blocks, nil
	})
}

// blocklistVersionsKey keys one listing's verdicts: the tenant, the package and
// a digest of the versions listed, computed on every listing request and so a
// fast hash rather than a cryptographic one.
func blocklistVersionsKey(tenantID string, art registry.Artifact, versions []string) string {
	var h maphash.Hash
	h.SetSeed(listingSeed)
	for _, v := range versions {
		_, _ = h.WriteString(v) // a maphash.Hash never fails a write
		_ = h.WriteByte(0)
	}
	return "versions\x00" + tenantID + "\x00" + art.Ecosystem + "\x00" + art.Name + "\x00" + strconv.FormatBool(art.Hosted) +
		"\x00" + strconv.Itoa(len(versions)) + "\x00" + strconv.FormatUint(h.Sum64(), 16)
}

// lastBlock returns key's verdict if it is a Block that expired no longer ago
// than blocklistStaleBlockTTL.
func (c *CachedBlocklistChecker) lastBlock(key string) (policy.Verdict, bool) {
	entry, ok := c.entries.Load(key)
	if !ok || entry.verdict.Decision != policy.Block || time.Now().After(entry.expiresAt.Add(blocklistStaleBlockTTL)) {
		return policy.Verdict{}, false
	}
	return entry.verdict, true
}

// sweepIfDue removes entries too old to be of use, at most once a sweep
// interval and off the request path. The first caller past the deadline does
// it; the rest see the deadline moved and carry on.
func (c *CachedBlocklistChecker) sweepIfDue(now time.Time) {
	next := c.nextSweep.Load()
	if now.UnixNano() < next || !c.nextSweep.CompareAndSwap(next, now.Add(blocklistSweepInterval).UnixNano()) {
		return
	}
	go c.entries.DeleteFunc(func(_ string, e blocklistCacheEntry) bool {
		if e.verdict.Decision == policy.Block {
			return now.After(e.expiresAt.Add(blocklistStaleBlockTTL))
		}
		return now.After(e.expiresAt)
	})
	go c.listings.DeleteFunc(func(_ string, e blocklistListingEntry) bool { return now.After(e.expiresAt) })
	go c.ecosystems.DeleteFunc(func(_ string, e blocklistEcosystemEntry) bool { return now.After(e.expiresAt) })
}

// Invalidate drops every cached verdict for tenantID+ecosystem+name,
// regardless of which version/path it was cached under. Called from
// enterprise/artifactgovernance's admin routes (via its CacheInvalidator
// interface, which this method satisfies structurally) right after a manual
// SetOverride/ClearOverride commits, so a manual block/unblock takes effect on
// the very next fetch instead of waiting out blocklistCacheTTL. A version-less
// override affects every version's decision, and the cache can't know in
// advance which already-cached versions that covers — so this drops every
// entry matching the (tenant, ecosystem, name) triple, not just one exact key.
// It walks the cache one shard at a time, which is the right tradeoff here:
// admin overrides are rare, unlike the Check calls this cache exists to speed up.
func (c *CachedBlocklistChecker) Invalidate(tenantID, ecosystem, name string) {
	c.gen.Add(1)
	c.entries.DeleteFunc(func(_ string, e blocklistCacheEntry) bool {
		return e.tenantID == tenantID && e.ecosystem == ecosystem && sameInvalidationName(ecosystem, e.name, name)
	})
	c.listings.DeleteFunc(func(_ string, e blocklistListingEntry) bool {
		return e.tenantID == tenantID && e.ecosystem == ecosystem && sameInvalidationName(ecosystem, e.name, name)
	})
	c.ecosystems.DeleteFunc(func(_ string, e blocklistEcosystemEntry) bool {
		return e.tenantID == tenantID && e.ecosystem == ecosystem
	})
}

// sameInvalidationName reports whether a cached verdict for entryName is
// affected by a change to name's override. A Go module's override applies to
// its escaped and its real spelling, and a block to every letter case.
func sameInvalidationName(eco, entryName, name string) bool {
	if base, _ := catalog.SplitEcosystem(eco); base == string(ecosystem.Go) {
		return strings.EqualFold(gomodpath.Canonical(entryName), gomodpath.Canonical(name))
	}
	return entryName == name
}

// InvalidateTenant drops every cached verdict for tenantID: a change to its
// settings can change what any package's check concludes.
func (c *CachedBlocklistChecker) InvalidateTenant(tenantID string) {
	c.gen.Add(1)
	c.entries.DeleteFunc(func(_ string, e blocklistCacheEntry) bool { return e.tenantID == tenantID })
	c.listings.DeleteFunc(func(_ string, e blocklistListingEntry) bool { return e.tenantID == tenantID })
	c.ecosystems.DeleteFunc(func(_ string, e blocklistEcosystemEntry) bool { return e.tenantID == tenantID })
}

// InvalidateAll drops every cached verdict: an organization's settings changed,
// which every one of its tenants inherits.
func (c *CachedBlocklistChecker) InvalidateAll() {
	c.gen.Add(1)
	c.entries.DeleteFunc(func(string, blocklistCacheEntry) bool { return true })
	c.listings.DeleteFunc(func(string, blocklistListingEntry) bool { return true })
	c.ecosystems.DeleteFunc(func(string, blocklistEcosystemEntry) bool { return true })
}

// blocklistCacheKey mirrors FetchMetadataLive's own key construction
// (cache.go) — tenantID + ":" + art.CacheKey(). CacheKey always folds in
// Path, so this disambiguates npm/pypi versions correctly even though
// art.Version is empty for them on the wire (see registry.Artifact.
// Version's doc) — tenantID+Ecosystem+Name+Version alone would collapse
// every npm version of the same package onto one cache entry.
//
// What a package's own file states (CatalogVersion, CatalogSource,
// CatalogLicense) is part of the key: the check made once the file has been read is a better-informed one
// than the check made from the request, and must not be answered by it.
func blocklistCacheKey(tenantID string, art registry.Artifact) string {
	key := tenantID + ":" + art.CacheKey()
	if art.CatalogVersion != "" || art.CatalogSource != "" {
		key += "|" + art.CatalogSource + "|" + art.CatalogVersion
	}
	if art.CatalogLicense != "" {
		key += "|license=" + art.CatalogLicense
	}
	if art.FactsUnreadable {
		key += "|unreadable"
	}
	// A hosted file and a mirrored one of the same name are judged on
	// different terms and must not share a verdict.
	if art.Hosted {
		key += "|hosted"
	}
	return key
}

var (
	_ BlocklistChecker          = (*CachedBlocklistChecker)(nil)
	_ BlocklistInvalidator      = (*CachedBlocklistChecker)(nil)
	_ BlocklistVersionsChecker  = (*CachedBlocklistChecker)(nil)
	_ BlocklistEcosystemChecker = (*CachedBlocklistChecker)(nil)
)
