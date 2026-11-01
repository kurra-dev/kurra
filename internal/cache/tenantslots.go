package cache

import (
	"container/list"
	"context"
	"sync"
)

// tenantSlots is a count of slots the tenants share. A tenant that holds
// half of them takes another only while more than a quarter are free, if
// another tenant holds one or waits for one: one tenant cannot take them all
// while others want them, and has them all when nobody else does. Waiters
// are served in arrival order, each freed slot handed to the first that may
// take it, so a release wakes one waiter, not every one.
type tenantSlots struct {
	mu       sync.Mutex
	max      int
	held     int
	byTenant map[string]int
	waiters  list.List // of *slotWaiter
	waiting  map[string]int
}

type slotWaiter struct {
	tenant string
	ready  chan struct{} // closed once the slot is handed over
}

func newTenantSlots(n int) *tenantSlots {
	return &tenantSlots{max: n, byTenant: make(map[string]int), waiting: make(map[string]int)}
}

// tryTake takes a slot for tenant if one may be had now.
func (s *tenantSlots) tryTake(tenant string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takeLocked(tenant)
}

func (s *tenantSlots) mayTakeLocked(tenant string) bool {
	if s.held >= s.max {
		return false
	}
	mine := s.byTenant[tenant]
	return mine < s.max/2 || s.max-s.held > s.max/4 || !s.othersWantLocked(tenant, mine)
}

func (s *tenantSlots) takeLocked(tenant string) bool {
	if !s.mayTakeLocked(tenant) {
		return false
	}
	s.held++
	s.byTenant[tenant]++
	return true
}

func (s *tenantSlots) othersWantLocked(tenant string, mine int) bool {
	if s.held-mine > 0 {
		return true
	}
	for t, n := range s.waiting {
		if t != tenant && n > 0 {
			return true
		}
	}
	return false
}

// take waits until ctx ends for a slot for tenant, behind those already
// waiting, and returns its release.
func (s *tenantSlots) take(ctx context.Context, tenant string) (func(), error) {
	s.mu.Lock()
	if s.waiters.Len() == 0 && s.takeLocked(tenant) {
		s.mu.Unlock()
		return s.releaser(tenant), nil
	}
	w := &slotWaiter{tenant: tenant, ready: make(chan struct{})}
	elem := s.waiters.PushBack(w)
	s.waiting[tenant]++
	s.mu.Unlock()

	select {
	case <-w.ready:
		return s.releaser(tenant), nil
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-w.ready:
		// Handed a slot as ctx ended: give it to the next waiter.
		s.releaseLocked(tenant)
	default:
		s.waiters.Remove(elem)
		s.unwaitLocked(tenant)
		s.handOffLocked()
	}
	return noRelease, ctx.Err()
}

func (s *tenantSlots) releaser(tenant string) func() {
	var once sync.Once
	return func() { once.Do(func() { s.release(tenant) }) }
}

// release gives tenant's slot back, to the first waiter that may take it.
func (s *tenantSlots) release(tenant string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked(tenant)
}

func (s *tenantSlots) releaseLocked(tenant string) {
	s.held--
	if s.byTenant[tenant]--; s.byTenant[tenant] <= 0 {
		delete(s.byTenant, tenant)
	}
	s.handOffLocked()
}

// handOffLocked gives free slots to the waiters, in arrival order, that may
// take them.
func (s *tenantSlots) handOffLocked() {
	for e := s.waiters.Front(); e != nil && s.held < s.max; {
		next := e.Next()
		w, _ := e.Value.(*slotWaiter)
		// Counted as waiting no longer while its share is weighed.
		s.unwaitLocked(w.tenant)
		if s.takeLocked(w.tenant) {
			s.waiters.Remove(e)
			close(w.ready)
		} else {
			s.waiting[w.tenant]++
		}
		e = next
	}
}

func (s *tenantSlots) unwaitLocked(tenant string) {
	if s.waiting[tenant]--; s.waiting[tenant] <= 0 {
		delete(s.waiting, tenant)
	}
}

// inUse is the slots held.
func (s *tenantSlots) inUse() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}
