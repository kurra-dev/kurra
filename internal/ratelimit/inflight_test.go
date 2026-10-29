package ratelimit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInflight_CapsHoldersPerKey(t *testing.T) {
	s := NewInflight()
	ctx := context.Background()
	r1, err := s.Acquire(ctx, "a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, "a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, "b", 2); err != nil {
		t.Fatalf("another key waited on a's slots: %v", err)
	}

	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(short, "a", 2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("third holder of a: err = %v, want the deadline", err)
	}
	if got := s.InUse("a"); got != 2 {
		t.Fatalf("in use = %d, want 2 after a waiter gave up", got)
	}

	r1()
	r1() // a second release does nothing
	if got := s.InUse("a"); got != 1 {
		t.Fatalf("in use = %d after one release, want 1", got)
	}
}

func TestInflight_ZeroMaxDoesNotLimit(t *testing.T) {
	s := NewInflight()
	for range 100 {
		if _, err := s.Acquire(context.Background(), "a", 0); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.InUse("a"); got != 0 {
		t.Fatalf("in use = %d with no limit, want 0", got)
	}
}

// Waiters are handed slots in the order they came.
func TestInflight_WaitersLeaveInOrder(t *testing.T) {
	s := NewInflight()
	ctx := context.Background()
	release, _ := s.Acquire(ctx, "a", 1)

	var order []int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Acquire(ctx, "a", 1)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
			r()
		}()
		waitForWaiters(t, s, "a", i+1)
	}
	release()
	wg.Wait()
	for i, got := range order {
		if got != i {
			t.Fatalf("order = %v, want arrival order", order)
		}
	}
}

// A waiter that gives up leaves the queue, and the one behind it moves up.
func TestInflight_CancelledWaiterFreesItsPlace(t *testing.T) {
	s := NewInflight()
	ctx := context.Background()
	release, _ := s.Acquire(ctx, "a", 1)

	cancelCtx, cancel := context.WithCancel(ctx)
	gaveUp := make(chan error, 1)
	go func() {
		_, err := s.Acquire(cancelCtx, "a", 1)
		gaveUp <- err
	}()
	waitForWaiters(t, s, "a", 1)
	got := make(chan func(), 1)
	go func() {
		r, err := s.Acquire(ctx, "a", 1)
		if err != nil {
			t.Error(err)
		}
		got <- r
	}()
	waitForWaiters(t, s, "a", 2)

	cancel()
	if err := <-gaveUp; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: err = %v", err)
	}
	release()
	select {
	case r := <-got:
		r()
	case <-time.After(time.Second):
		t.Fatal("the waiter behind a cancelled one never got the slot")
	}
	if n := s.InUse("a"); n != 0 {
		t.Fatalf("in use = %d, want 0", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.keys) != 0 {
		t.Fatalf("an idle key is still remembered: %v", s.keys)
	}
}

// Never more than max holders at once, under contention and cancellation.
func TestInflight_NeverOverMax(t *testing.T) {
	const maxHolders = 4
	s := NewInflight()
	var cur, peak atomic.Int32
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%7)*time.Millisecond)
			defer cancel()
			release, err := s.Acquire(ctx, "a", maxHolders)
			if err != nil {
				return
			}
			n := cur.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			cur.Add(-1)
			release()
		})
	}
	wg.Wait()
	if p := peak.Load(); p > maxHolders {
		t.Fatalf("peak holders = %d, want at most %d", p, maxHolders)
	}
	if n := s.InUse("a"); n != 0 {
		t.Fatalf("in use = %d after every holder released, want 0", n)
	}
}

func waitForWaiters(t *testing.T, s *Inflight, key string, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		k := s.keys[key]
		got := 0
		if k != nil {
			got = k.waiters.Len()
		}
		s.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("never saw %d waiters on %s", n, key)
}
