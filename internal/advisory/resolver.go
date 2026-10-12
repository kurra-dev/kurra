package advisory

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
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
	// OnChange, if set, is called whenever Resolve writes a cacheable pair
	// to Store whose advisories differ from what was there before (or
	// where nothing was cached before at all) — the hook a periodic sweep
	// (see SweepArgs) uses to detect "something changed" without a second
	// Store read. Nil is a no-op — every existing caller of Resolve is
	// unaffected.
	//
	// hadOld is false when nothing was cached for this pair before this
	// fetch (oldAdvisories is nil in that case); true when a (possibly
	// stale) row already existed, in which case oldAdvisories is that
	// row's value. newAdvisories is always the just-fetched value now
	// written to Store.
	//
	// Never called for a passthrough pair (never cache-written at all —
	// see Resolve's doc) or for a pair served straight from a fresh cache
	// row (no fetch happened, so there's nothing to compare).
	//
	// The two advisories values are compared structurally, not by raw
	// bytes — two fetches of semantically-identical advisory JSON aren't
	// guaranteed byte-identical (object key order, array order). See
	// advisoriesEqual's doc for exactly what "structurally equal" means
	// here.
	OnChange func(ctx context.Context, ecosystem string, nv NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage)

	// inflight coalesces concurrent Resolve calls fetching the same
	// cacheable pair into one upstream call.
	inflight inflight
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
	// hadOld/oldAdvisories carry the Store row read during miss-detection
	// (if any) through to the OnChange comparison after the batch fetch
	// returns — see Resolver.OnChange's doc. Only meaningful when
	// cacheable is true; never populated for a passthrough pair.
	hadOld        bool
	oldAdvisories json.RawMessage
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

		m := missPair{NameVersion: p, cacheable: true}
		if ok {
			// A stale (not missing) row — carry it through for
			// Resolver.OnChange's post-fetch comparison.
			m.hadOld = true
			m.oldAdvisories = entry.Advisories
		}
		misses = append(misses, m)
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

		waits, err := r.fetchChunk(ctx, ecosystem, misses[start:end], results, true)
		if err != nil {
			return nil, err
		}

		// A pair another Resolve call was already fetching: take its
		// answer. If that call failed (its own request may have been
		// cancelled), fetch the pair here without coalescing.
		var retry []missPair
		for _, w := range waits {
			select {
			case <-w.flight.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if w.flight.err != nil {
				retry = append(retry, w.missPair)
				continue
			}
			results[w.NameVersion] = w.flight.data
		}
		if len(retry) > 0 {
			if _, err := r.fetchChunk(ctx, ecosystem, retry, results, false); err != nil {
				return nil, err
			}
		}
	}

	return results, nil
}

// waitedPair is a cacheable pair another Resolve call is already fetching.
type waitedPair struct {
	missPair
	flight *flight
}

// fetchChunk fetches chunk with one FetchBatch call, writes the cacheable
// results to Store and records every result in results. With coalesce set, a
// cacheable pair already in flight elsewhere is left out of the fetch and
// returned to wait on instead; the pairs this call does fetch are published
// to anyone waiting on them.
func (r *Resolver) fetchChunk(ctx context.Context, ecosystem string, chunk []missPair, results map[NameVersion]json.RawMessage, coalesce bool) (waits []waitedPair, err error) {
	var (
		fetch   = make([]missPair, 0, len(chunk))
		claimed = make(map[NameVersion]*flight)
	)
	for _, m := range chunk {
		if coalesce && m.cacheable {
			f, leader := r.inflight.claim(flightKey{ecosystem, m.NameVersion})
			if !leader {
				waits = append(waits, waitedPair{missPair: m, flight: f})
				continue
			}
			claimed[m.NameVersion] = f
		}
		fetch = append(fetch, m)
	}
	// Whatever is still claimed when this returns failed or panicked: let
	// the waiters fetch it themselves.
	defer func() {
		for nv, f := range claimed {
			cause := err
			if cause == nil {
				cause = fmt.Errorf("advisory: fetch of %s@%s did not complete", nv.Name, nv.Version)
			}
			r.inflight.release(flightKey{ecosystem, nv}, f, nil, cause)
		}
	}()
	if len(fetch) == 0 {
		return waits, nil
	}

	fetchPairs := make([]NameVersion, len(fetch))
	for i, m := range fetch {
		fetchPairs[i] = m.NameVersion
	}

	fetched, err := r.FetchBatch(ctx, fetchPairs)
	if err != nil {
		return nil, fmt.Errorf("advisory: batch fetch: %w", err)
	}

	checkedAt := time.Now()
	for _, m := range fetch {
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
			if r.OnChange != nil && (!m.hadOld || !advisoriesEqual(m.oldAdvisories, data)) {
				r.OnChange(ctx, ecosystem, m.NameVersion, m.hadOld, m.oldAdvisories, data)
			}
			if f, ok := claimed[m.NameVersion]; ok {
				r.inflight.release(flightKey{ecosystem, m.NameVersion}, f, data, nil)
				delete(claimed, m.NameVersion)
			}
		}
	}
	return waits, nil
}

// advisoriesEqual reports whether a and b — two raw advisories JSON
// arrays (see Entry.Advisories' doc) — are structurally equal: same set
// of advisory objects, regardless of the order upstream returned them in
// or the key order within each object. It does this by re-marshaling
// each array element after a generic unmarshal (encoding/json.Marshal
// always emits a map's keys in sorted order, so this canonicalizes key
// order) and then sorting the resulting strings (so this canonicalizes
// element order too) before comparing.
//
// This guarantees "same advisories, reordered or re-serialized" never
// looks like a change. It does NOT guarantee anything about two
// genuinely different advisory objects that happen to serialize
// differently in some exotic way (e.g. a field present with a JSON
// `null` vs. simply absent) — those are, correctly, still treated as
// different, since they are different.
//
// A malformed a or b (shouldn't happen — both always come from Store or
// FetchBatch, which only ever produce/round-trip valid JSON) is treated
// as "changed" rather than silently swallowed, so a hook consumer is
// never skipped over data it can't actually compare.
func advisoriesEqual(a, b json.RawMessage) bool {
	na, errA := canonicalAdvisorySet(a)
	nb, errB := canonicalAdvisorySet(b)
	if errA != nil || errB != nil {
		return false
	}
	return reflect.DeepEqual(na, nb)
}

// canonicalAdvisorySet unmarshals raw (a JSON array of advisory objects)
// into a sorted slice of each element's canonical JSON form — see
// advisoriesEqual's doc for why. An empty/nil raw yields a nil slice, no
// error.
func canonicalAdvisorySet(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		return nil, err
	}

	out := make([]string, 0, len(elems))
	for _, e := range elems {
		var v any
		if err := json.Unmarshal(e, &v); err != nil {
			return nil, err
		}
		canon, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out = append(out, string(canon))
	}
	sort.Strings(out)
	return out, nil
}
