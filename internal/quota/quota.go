// Package quota tracks Docker Hub's reported pull-rate quota per
// tenant+upstream — the RateLimit-Limit/RateLimit-Remaining/Retry-After
// signal Docker Hub sends on its own responses (see
// https://docs.docker.com/docker-hub/usage/pulls/) — so kurra can
// fail a request fast, before ever calling upstream, once it already
// knows the answer is "none left." Ground truth reported by Docker Hub
// itself; a supplement to, not a replacement for, internal/ratelimit's
// own predictive token bucket. Docker-Hub-specific by design: no other
// OCI registry sends this header convention, so this package
// doesn't try to generalize it.
//
// Core (this package): the Store interface, MemStore (a process-local
// implementation), and the cache.UpstreamQuota Adapter — every build
// gets single-instance quota visibility for free. The Valkey-backed
// Store, so an observation from one HA replica is visible to every
// other one, is enterprise/quota/valkey — a distinct capability
// (entitlement.FeatureDistributedRuntime), not a prerequisite for
// quota tracking existing at all.
package quota

import (
	"context"
	"sync"
	"time"
)

// Quota is a point-in-time snapshot of Docker Hub's reported quota for
// one tenant+upstream.
type Quota struct {
	Limit     int
	Remaining int
	// ResetAt is when Remaining is assumed to become available again.
	// Docker Hub's headers only ever give a window *length*, never a
	// reset timestamp, so this is an approximation from one observation:
	// ObservedAt + Retry-After when the response was a 429 (Docker Hub's
	// own countdown — the more precise of the two signals it sends), or
	// ObservedAt + the RateLimit-Limit window otherwise, on the
	// assumption that window just started.
	ResetAt    time.Time
	ObservedAt time.Time
}

// Exhausted reports whether q still bars a request as of now.
func (q Quota) Exhausted(now time.Time) bool {
	return q.Remaining <= 0 && now.Before(q.ResetAt)
}

// Store persists Quota snapshots, keyed by an opaque string the caller
// composes — internal/cache keys by tenant+upstream, since one tenant's
// upstream credential has its own quota. Get's second return is
// false when nothing has been observed for key yet, not an error; a
// Store implementation is expected to fail open on its own backend
// trouble (enterprise/quota/valkey.Store treats a timeout the same as
// "nothing observed") since this is a proactive optimization, not a
// hard limiter — a lookup failure must never block a fetch that the
// real upstream might still allow.
type Store interface {
	Get(ctx context.Context, key string) (Quota, bool, error)
	Set(ctx context.Context, key string, q Quota) error
}

// MemStore is an in-memory Ledger — process-local, for tests, a
// single-replica deployment, or the default fallback every build gets
// regardless of license (see Adapter's doc). Safe for concurrent use: each
// call is one critical section.
type MemStore struct {
	mu      sync.Mutex
	entries map[string]*keyState
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{entries: make(map[string]*keyState)}
}

// state is key's state, created empty; the caller holds m.mu.
func (m *MemStore) state(key string) *keyState {
	s, ok := m.entries[key]
	if !ok {
		s = &keyState{}
		m.entries[key] = s
	}
	return s
}

func (m *MemStore) Get(_ context.Context, key string) (Quota, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.entries[key]
	if !ok || !s.known() {
		return Quota{}, false, nil
	}
	return s.q, true, nil
}

func (m *MemStore) Set(_ context.Context, key string, q Quota) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state(key)
	s.q, s.has, s.zero = q, true, q.Remaining <= 0
	return nil
}

// Reserve implements Ledger.
func (m *MemStore) Reserve(_ context.Context, key string, claim Claim, take bool, now time.Time) (Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state(key).reserve(claim, take, now), nil
}

// Position implements Ledger.
func (m *MemStore) Position(_ context.Context, key string) (Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state(key).position(), nil
}

// Settle implements Ledger.
func (m *MemStore) Settle(_ context.Context, key string, claim Claim, st Settlement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state(key).settle(claim, st)
	return nil
}

var _ Ledger = (*MemStore)(nil)
