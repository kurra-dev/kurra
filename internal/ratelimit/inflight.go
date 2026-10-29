package ratelimit

import (
	"container/list"
	"context"
	"sync"
	"sync/atomic"
)

// Inflight caps how many callers hold a slot of each key at once, and queues
// the rest in arrival order until a slot frees or their context ends. Keys are
// created on first use and forgotten once nothing holds or waits on them. It
// counts within one process only. Safe for concurrent use.
type Inflight struct {
	mu   sync.Mutex
	keys map[string]*inflightKey
}

type inflightKey struct {
	held    int
	max     int
	waiters list.List // of chan struct{}, closed when the slot is handed over
}

// NewInflight returns an Inflight with nothing held.
func NewInflight() *Inflight {
	return &Inflight{keys: make(map[string]*inflightKey)}
}

// Acquire takes one of key's max slots, waiting behind earlier callers until
// one frees or ctx is done; then it returns ctx's error and holds nothing.
// max <= 0 never waits and holds nothing. release gives the slot back; it is
// never nil, and calls after the first do nothing.
func (s *Inflight) Acquire(ctx context.Context, key string, max int) (release func(), err error) {
	if max <= 0 {
		return func() {}, nil
	}
	s.mu.Lock()
	k := s.keys[key]
	if k == nil {
		k = &inflightKey{}
		s.keys[key] = k
	}
	k.max = max
	if k.held < max && k.waiters.Len() == 0 {
		k.held++
		s.mu.Unlock()
		return s.releaser(key, k), nil
	}
	ready := make(chan struct{})
	elem := k.waiters.PushBack(ready)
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
	}
	s.handOff(key, k)
	s.mu.Unlock()
	return func() {}, ctx.Err()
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

func (s *Inflight) releaser(key string, k *inflightKey) func() {
	var done atomic.Bool
	return func() {
		if !done.CompareAndSwap(false, true) {
			return
		}
		s.mu.Lock()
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
		k.held++
		close(ready)
	}
	if k.held == 0 && k.waiters.Len() == 0 && s.keys[key] == k {
		delete(s.keys, key)
	}
}
