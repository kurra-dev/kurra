package ratelimit

import (
	"container/list"
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Inflight caps how many callers hold a slot of each key at once, and queues
// the rest in arrival order until a slot frees or their context ends. Keys are
// created on first use and forgotten once nothing holds or waits on them. It
// counts within one process only. Safe for concurrent use.
type Inflight struct {
	mu   sync.Mutex
	keys map[string]*inflightKey
	// holds keeps each key's hold measure once the key is forgotten, so a
	// burst after a quiet spell still has one; it is cleared at maxHolds.
	holds   map[string]time.Duration
	waiting atomic.Int64
}

// maxHolds bounds the hold measures kept for idle keys.
const maxHolds = 4096

type inflightKey struct {
	held    int
	max     int
	waiters list.List // of chan struct{}, closed when the slot is handed over
	// hold is a moving average of how long a slot is held, to estimate how
	// long the queue takes to drain.
	hold time.Duration
}

// QueueFullError is returned by Acquire when key already has as many callers
// waiting as it allows.
type QueueFullError struct {
	// Wait is how long the callers ahead are expected to take to be served,
	// from how long slots have been held; 0 when there is no measure yet.
	Wait time.Duration
}

func (e *QueueFullError) Error() string { return "ratelimit: too many callers waiting for a slot" }

// NewInflight returns an Inflight with nothing held.
func NewInflight() *Inflight {
	return &Inflight{keys: make(map[string]*inflightKey), holds: make(map[string]time.Duration)}
}

// Acquire takes one of key's max slots, waiting behind earlier callers until
// one frees or ctx is done; then it returns ctx's error and holds nothing.
// max <= 0 never waits and holds nothing. release gives the slot back; it is
// never nil, and calls after the first do nothing.
func (s *Inflight) Acquire(ctx context.Context, key string, max int) (release func(), err error) {
	return s.AcquireQueued(ctx, key, max, 0, 0)
}

// AcquireQueued is Acquire with a bound on the wait line: it refuses at once,
// with a *QueueFullError, when queue callers already wait for key (queue <= 0
// does not bound it), or when the callers ahead are expected to take longer
// than maxWait to be served (maxWait <= 0, or no measure yet, does not
// refuse on that).
func (s *Inflight) AcquireQueued(ctx context.Context, key string, max, queue int, maxWait time.Duration) (release func(), err error) {
	if max <= 0 {
		return func() {}, nil
	}
	s.mu.Lock()
	k := s.keys[key]
	if k == nil {
		k = &inflightKey{hold: s.holds[key]}
		s.keys[key] = k
	}
	k.max = max
	if k.held < max && k.waiters.Len() == 0 {
		k.held++
		s.mu.Unlock()
		return s.releaser(key, k), nil
	}
	if (queue > 0 && k.waiters.Len() >= queue) || (maxWait > 0 && k.hold > 0 && k.drain() > maxWait) {
		wait := k.drain()
		s.forgetIfIdle(key, k)
		s.mu.Unlock()
		return func() {}, &QueueFullError{Wait: wait}
	}
	ready := make(chan struct{})
	elem := k.waiters.PushBack(ready)
	s.waiting.Add(1)
	s.mu.Unlock()

	select {
	case <-ready:
		return s.releaser(key, k), nil
	case <-ctx.Done():
	}
	s.mu.Lock()
	select {
	case <-ready:
		// Handed a slot as ctx ended: give it to the next waiter.
		k.held--
	default:
		k.waiters.Remove(elem)
		s.waiting.Add(-1)
	}
	s.handOff(key, k)
	s.mu.Unlock()
	return func() {}, ctx.Err()
}

// drain is how long the callers waiting for k are expected to take to be
// served. s.mu must be held.
func (k *inflightKey) drain() time.Duration {
	return time.Duration(k.waiters.Len()+1) * k.hold / time.Duration(max(k.max, 1))
}

// Drain is how long a caller joining key's queue now is expected to wait for
// a slot, from how long slots have been held; 0 when there is no measure.
func (s *Inflight) Drain(key string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := s.keys[key]; k != nil {
		return k.drain()
	}
	return s.holds[key]
}

// InUse returns how many slots of key are held.
func (s *Inflight) InUse(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := s.keys[key]; k != nil {
		return k.held
	}
	return 0
}

// Waiting returns how many callers wait for a slot, across every key.
func (s *Inflight) Waiting() int64 { return s.waiting.Load() }

func (s *Inflight) releaser(key string, k *inflightKey) func() {
	var done atomic.Bool
	start := time.Now()
	return func() {
		if !done.CompareAndSwap(false, true) {
			return
		}
		held := time.Since(start)
		s.mu.Lock()
		if k.hold == 0 {
			k.hold = held
		} else {
			k.hold += (held - k.hold) / 8
		}
		k.held--
		s.handOff(key, k)
		s.mu.Unlock()
	}
}

// handOff gives free slots to the waiters at the front, and forgets k once
// it is idle. s.mu must be held.
func (s *Inflight) handOff(key string, k *inflightKey) {
	for k.held < k.max && k.waiters.Len() > 0 {
		ready, _ := k.waiters.Remove(k.waiters.Front()).(chan struct{})
		s.waiting.Add(-1)
		k.held++
		close(ready)
	}
	s.forgetIfIdle(key, k)
}

func (s *Inflight) forgetIfIdle(key string, k *inflightKey) {
	if k.held == 0 && k.waiters.Len() == 0 && s.keys[key] == k {
		delete(s.keys, key)
		if k.hold > 0 {
			if len(s.holds) >= maxHolds {
				clear(s.holds)
			}
			s.holds[key] = k.hold
		}
	}
}
