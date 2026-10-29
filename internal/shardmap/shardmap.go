// Package shardmap is a string-keyed map split into independently locked
// shards, for state that every request touches.
//
// A single mutex over a map serializes every goroutine that reads it, however
// briefly each holds the lock, and any operation that walks the map (a sweep, an
// invalidation) stops them all for as long as the walk takes. Here a key is
// hashed to one of a fixed number of shards, so unrelated keys do not contend
// and a walk holds one shard at a time.
//
// The functions passed to Update, DeleteFunc, Range and Drain's callers run
// under a shard's lock where stated and must not call back into the map.
package shardmap

import (
	"hash/maphash"
	"sync"
)

// DefaultShards is a shard count that keeps contention low on machines with
// dozens of cores at a cost of a few kilobytes.
const DefaultShards = 64

type shard[V any] struct {
	mu sync.Mutex
	m  map[string]V
}

// Map is a sharded map from string to V. The zero value is not usable; use New.
type Map[V any] struct {
	shards []*shard[V]
	mask   uint64
	seed   maphash.Seed
}

// New returns a Map with n shards, rounded up to a power of two (at least one).
func New[V any](n int) *Map[V] {
	size := 1
	for size < n {
		size <<= 1
	}
	mask := uint64(size - 1) //nolint:gosec // size is a positive power of two
	m := &Map[V]{shards: make([]*shard[V], size), mask: mask, seed: maphash.MakeSeed()}
	for i := range m.shards {
		m.shards[i] = &shard[V]{m: make(map[string]V)}
	}
	return m
}

func (m *Map[V]) shardFor(key string) *shard[V] {
	return m.shards[maphash.String(m.seed, key)&m.mask]
}

// Load returns the value stored under key.
func (m *Map[V]) Load(key string) (V, bool) {
	s := m.shardFor(key)
	s.mu.Lock()
	v, ok := s.m[key]
	s.mu.Unlock()
	return v, ok
}

// Store sets key to v.
func (m *Map[V]) Store(key string, v V) {
	s := m.shardFor(key)
	s.mu.Lock()
	s.m[key] = v
	s.mu.Unlock()
}

// LoadOrStore returns the value already under key, or stores and returns v.
// loaded is true when the value was already there.
func (m *Map[V]) LoadOrStore(key string, v V) (actual V, loaded bool) {
	s := m.shardFor(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.m[key]; ok {
		return old, true
	}
	s.m[key] = v
	return v, false
}

// Delete removes key.
func (m *Map[V]) Delete(key string) {
	s := m.shardFor(key)
	s.mu.Lock()
	delete(s.m, key)
	s.mu.Unlock()
}

// Update replaces key's value with what fn returns, atomically: fn sees the
// current value (the zero value and ok false when there is none) and returns
// the new one and whether to keep the key. fn runs under the shard's lock.
func (m *Map[V]) Update(key string, fn func(old V, ok bool) (next V, keep bool)) {
	m.UpdateBounded(key, 0, fn)
}

// UpdateBounded is Update that, when it adds a key to a shard already holding
// perShardMax entries (zero or less means no bound), first evicts one arbitrary
// other entry of that shard. It reports whether it evicted.
func (m *Map[V]) UpdateBounded(key string, perShardMax int, fn func(old V, ok bool) (next V, keep bool)) (evicted bool) {
	s := m.shardFor(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.m[key]
	next, keep := fn(old, ok)
	switch {
	case keep:
		if !ok && perShardMax > 0 && len(s.m) >= perShardMax {
			for k := range s.m {
				delete(s.m, k)
				evicted = true
				break
			}
		}
		s.m[key] = next
	case ok:
		delete(s.m, key)
	}
	return evicted
}

// StoreBounded sets key to v, first evicting one arbitrary entry of the key's
// shard if the shard already holds perShardMax entries and key is not among
// them. It reports whether it evicted. Eviction is O(1), which is the point:
// a bound that scans for the best victim turns a full cache into a quadratic one.
func (m *Map[V]) StoreBounded(key string, v V, perShardMax int) (evicted bool) {
	s := m.shardFor(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.m[key]; !exists && len(s.m) >= perShardMax {
		for k := range s.m {
			delete(s.m, k)
			evicted = true
			break
		}
	}
	s.m[key] = v
	return evicted
}

// Len is the number of entries. It locks each shard in turn, so it is exact
// only when nothing is writing.
func (m *Map[V]) Len() int {
	n := 0
	for _, s := range m.shards {
		s.mu.Lock()
		n += len(s.m)
		s.mu.Unlock()
	}
	return n
}

// DeleteFunc removes every entry fn reports true for and returns how many. fn
// runs under a shard's lock; one shard is held at a time.
func (m *Map[V]) DeleteFunc(fn func(key string, v V) bool) int {
	removed := 0
	for _, s := range m.shards {
		s.mu.Lock()
		for k, v := range s.m {
			if fn(k, v) {
				delete(s.m, k)
				removed++
			}
		}
		s.mu.Unlock()
	}
	return removed
}

// Range passes each entry to fn, which runs under a shard's lock; one shard is
// held at a time.
func (m *Map[V]) Range(fn func(key string, v V)) {
	for _, s := range m.shards {
		s.mu.Lock()
		for k, v := range s.m {
			fn(k, v)
		}
		s.mu.Unlock()
	}
}

// Drain empties the map, passing each entry to fn. The shard's contents are
// swapped out under its lock and fn runs after the lock is released, so fn
// may do slow work and may call back into the map.
func (m *Map[V]) Drain(fn func(key string, v V)) {
	for _, s := range m.shards {
		s.mu.Lock()
		taken := s.m
		s.m = make(map[string]V)
		s.mu.Unlock()
		for k, v := range taken {
			fn(k, v)
		}
	}
}
