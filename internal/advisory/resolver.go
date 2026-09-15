package advisory

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// defaultBatchSize bounds how many (name, version) pairs Resolver.Resolve
// sends to one BatchFetchFunc call — unmeasured, a conservative starting
// default; revisit once real traffic data exists. See Resolver.BatchSize.
const defaultBatchSize = 300

// BatchFetchFunc fetches fresh advisory data for a batch of pairs from
// upstream — Resolver calls this only for pairs it can't (or won't, for
// passthrough pairs — see Resolve's doc) serve from Store. Deliberately
// decoupled from any HTTP/adapter specifics so Resolver stays testable
// without a fake HTTP server: the real implementation (built in
// cmd/kurra, wrapping registry/npm.Adapter.FetchSecurityJSON) lives
// outside this package. A pair with no advisories may be omitted from
// the returned map entirely (matching real registry.npmjs.org's own
// advisories/bulk behavior — verified live: a clean package's key is
// absent from the response, not present with an empty array) — Resolve
// treats an absent pair as "confirmed clean", not as an error.
type BatchFetchFunc func(ctx context.Context, pairs []NameVersion) (map[NameVersion]json.RawMessage, error)

// Resolver is the cache-lookup → upstream-batch-fetch → cache-write
// orchestration shared by both npm security-advisory endpoints' shapers
// (bulk.go, quick.go). One Resolver is built once (cmd/kurra) and shared
// across every request that reaches the shared default npm upstream —
// see internal/api/npm.go's proxyNpmSecurity.
type Resolver struct {
	Store Store
	TTL   time.Duration
	// FetchBatch is the upstream batch-fetch callback — see
	// BatchFetchFunc's doc.
	FetchBatch BatchFetchFunc
	// BatchSize caps how many pairs one FetchBatch call receives —
	// defaults to defaultBatchSize (300, unmeasured) via NewResolver;
	// exported so a caller (or a test) can override it. <= 0 is treated
	// as the default.
	BatchSize int
}

// NewResolver builds a Resolver with the default BatchSize — see
// Resolver.BatchSize's doc to override it.
func NewResolver(store Store, ttl time.Duration, fetchBatch BatchFetchFunc) *Resolver {
	return &Resolver{Store: store, TTL: ttl, FetchBatch: fetchBatch, BatchSize: defaultBatchSize}
}

// missPair is one pair queued for an upstream fetch — cacheable tracks
// whether it came from Resolve's pairs argument (exact version, written
// back to Store once fetched) or its passthrough argument (a real range/
// specifier that must never be cache-keyed — see Resolve's doc).
type missPair struct {
	NameVersion
	cacheable bool
}

// Resolve answers every pair in pairs (exact versions) and passthrough
// (ranges/specifiers the caller's parser couldn't resolve to one
// version) for ecosystem, returning every pair's advisories merged into
// one map — cache hits, freshly-fetched cacheable misses, and
// passthrough results alike.
//
// pairs are looked up in Store first: a row fresher than TTL is served
// straight from cache, no upstream call at all. Anything not fresh
// (missing, or stale) is queued for an upstream batch fetch, and every
// fetched result is written back to Store with checked_at = now — this
// is the only path that ever writes to Store.
//
// passthrough pairs are never looked up or written to Store — a pair
// that isn't a single resolved version isn't safe to cache-key (kurra
// would have to reimplement semver range intersection against each
// advisory's own vulnerable_versions field to know which future exact
// versions a cached range-keyed row would even apply to). They always go
// straight into the same upstream batch as cacheable misses, just
// without ever touching Store.
//
// Both queues are chunked into BatchSize-sized groups before each
// FetchBatch call — see BatchSize's doc. A request with zero misses
// (everything served from a fresh cache row) never calls FetchBatch at
// all.
func (r *Resolver) Resolve(ctx context.Context, ecosystem string, pairs, passthrough []NameVersion) (map[NameVersion]json.RawMessage, error) {
	results := make(map[NameVersion]json.RawMessage, len(pairs)+len(passthrough))

	var misses []missPair
	seen := make(map[NameVersion]bool, len(pairs))
	now := time.Now()
	for _, p := range pairs {
		if seen[p] {
			continue
		}
		seen[p] = true

		entry, ok, err := r.Store.Get(ctx, ecosystem, p.Name, p.Version)
		if err != nil {
			return nil, fmt.Errorf("advisory: cache lookup %s@%s: %w", p.Name, p.Version, err)
		}
		if ok && now.Sub(entry.CheckedAt) <= r.TTL {
			results[p] = entry.Advisories
			continue
		}
		misses = append(misses, missPair{NameVersion: p, cacheable: true})
	}

	// passthrough is never deduplicated against pairs or Store-checked —
	// every occurrence always goes upstream, every call, per the doc
	// above.
	for _, p := range passthrough {
		misses = append(misses, missPair{NameVersion: p, cacheable: false})
	}

	batchSize := r.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	for start := 0; start < len(misses); start += batchSize {
		end := min(start+batchSize, len(misses))
		chunk := misses[start:end]

		fetchPairs := make([]NameVersion, len(chunk))
		for i, m := range chunk {
			fetchPairs[i] = m.NameVersion
		}

		fetched, err := r.FetchBatch(ctx, fetchPairs)
		if err != nil {
			return nil, fmt.Errorf("advisory: batch fetch: %w", err)
		}

		checkedAt := time.Now()
		for _, m := range chunk {
			data, ok := fetched[m.NameVersion]
			if !ok {
				// Absent from the fetch result means "confirmed no
				// advisories" — see BatchFetchFunc's doc — not a
				// missing answer.
				data = json.RawMessage(`[]`)
			}
			results[m.NameVersion] = data

			if m.cacheable {
				if err := r.Store.Set(ctx, ecosystem, m.Name, m.Version, data, checkedAt); err != nil {
					return nil, fmt.Errorf("advisory: cache write %s@%s: %w", m.Name, m.Version, err)
				}
			}
		}
	}

	return results, nil
}
