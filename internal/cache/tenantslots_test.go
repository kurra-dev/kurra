package cache

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Many waiters of several tenants are each handed a slot in turn, never more
// held than the slots, and nothing is held once they are done.
func TestTenantSlots_ManyWaitersAreHandedSlotsInTurn(t *testing.T) {
	s := newTenantSlots(4)
	var peak, now atomic.Int32
	var wg sync.WaitGroup
	for i := range 2000 {
		wg.Go(func() {
			release, err := s.take(context.Background(), fmt.Sprintf("t%d", i%3))
			if err != nil {
				t.Error(err)
				return
			}
			n := now.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			now.Add(-1)
			release()
		})
	}
	wg.Wait()
	if p := peak.Load(); p > 4 {
		t.Fatalf("peak held = %d, want at most 4", p)
	}
	if s.inUse() != 0 || s.waiters.Len() != 0 || len(s.waiting) != 0 {
		t.Fatalf("held %d, waiters %d, waiting %v after every taker left", s.inUse(), s.waiters.Len(), s.waiting)
	}
}

// A waiter that gives up leaves the line, and a slot handed to it as it gives
// up goes to the next one.
func TestTenantSlots_AWaiterThatGivesUpHoldsNothing(t *testing.T) {
	s := newTenantSlots(1)
	hold, _ := s.take(context.Background(), "a")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.take(ctx, "b"); err == nil {
		t.Fatal("took a slot that was held")
	}
	next := make(chan error, 1)
	go func() {
		release, err := s.take(context.Background(), "c")
		if err == nil {
			release()
		}
		next <- err
	}()
	waitUntil(t, "c waits", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.waiters.Len() == 1 })
	hold()
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	if s.inUse() != 0 || s.waiters.Len() != 0 {
		t.Fatalf("held %d, waiters %d", s.inUse(), s.waiters.Len())
	}
}
