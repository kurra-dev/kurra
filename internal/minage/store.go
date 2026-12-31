package minage

import (
	"context"
	"sync"
	"time"
)

// Key identifies one version of a package within a tenant's mirror.
type Key struct {
	TenantID   string
	RegistryID string
	Ecosystem  string
	Name       string
	Version    string
}

// Entry is what the store keeps for one version.
type Entry struct {
	// ReleasedAt is the upstream's statement of when the version was
	// published.
	ReleasedAt time.Time
	// FirstSeen is when this registry first learned of the version, by the
	// store's clock.
	FirstSeen time.Time
}

// Store persists upstream publish times, and when each version was first
// seen, so they are read from upstream once per version rather than per
// download.
type Store interface {
	// Get returns the stored entry for k; ok is false when there is none.
	Get(ctx context.Context, k Key) (e Entry, ok bool, err error)
	// PutMany stores the upstream's times for versions of k's package
	// (k.Version is ignored). A version with no row gets FirstSeen from the
	// store's clock; an existing row keeps its FirstSeen, so the earliest
	// writer wins.
	PutMany(ctx context.Context, k Key, times map[string]time.Time) error
	// LowerFirstSeen moves k's FirstSeen earlier to at, never later.
	LowerFirstSeen(ctx context.Context, k Key, at time.Time) error
	// Forget removes every row of a registry.
	Forget(ctx context.Context, tenantID, registryID string) error
}

// observation is an Entry plus whether the catalog was already asked for an
// earlier first contact.
type observation struct {
	Entry
	seeded bool
}

// memo is a small in-process cache in front of Store and upstream. A known
// entry is kept for known, so another replica's Forget or a lowered
// first-seen is picked up within it; an unknown publish time is remembered
// briefly so a package with no times does not hit upstream on every request.
type memo struct {
	mu      sync.Mutex
	max     int
	unknown time.Duration
	known   time.Duration
	now     func() time.Time
	entries map[Key]memoEntry
}

type memoEntry struct {
	observation
	expires time.Time
}

func newMemo(max int, unknownTTL, knownTTL time.Duration, now func() time.Time) *memo {
	return &memo{max: max, unknown: unknownTTL, known: knownTTL, now: now, entries: make(map[Key]memoEntry)}
}

// get reports the remembered observation for k. found is false when nothing
// usable is remembered; a found zero ReleasedAt means "known to be unknown".
func (m *memo) get(k Key) (observation, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[k]
	if !ok {
		return observation{}, false
	}
	if !m.now().Before(e.expires) {
		delete(m.entries, k)
		return observation{}, false
	}
	return e.observation, true
}

func (m *memo) put(k Key, o observation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.entries[k]; !exists && len(m.entries) >= m.max {
		m.evictLocked()
	}
	ttl := m.known
	if o.ReleasedAt.IsZero() {
		ttl = m.unknown
	}
	m.entries[k] = memoEntry{observation: o, expires: m.now().Add(ttl)}
}

// forgetRegistry drops everything remembered for one registry.
func (m *memo) forgetRegistry(tenantID, registryID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.entries {
		if k.TenantID == tenantID && k.RegistryID == registryID {
			delete(m.entries, k)
		}
	}
}

// evictLocked drops expired entries, then an arbitrary tenth of the rest.
func (m *memo) evictLocked() {
	now := m.now()
	for k, e := range m.entries {
		if !now.Before(e.expires) {
			delete(m.entries, k)
		}
	}
	for k := range m.entries {
		if len(m.entries) < m.max-m.max/10 {
			return
		}
		delete(m.entries, k)
	}
}
