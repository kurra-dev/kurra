package ratelimit

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"
)

// Waiters are given distinct slots one interval apart, so they leave at the
// configured rate however many arrive together, and each sleeps once instead of
// waking to race the others for the next token.
func TestTokenBucket_WaitersLeaveAtTheConfiguredRate(t *testing.T) {
	const rate, n = 200.0, 40
	tb := NewTokenBucket()
	if err := tb.Wait(context.Background(), "k", rate, 1); err != nil { // the burst
		t.Fatal(err)
	}

	start := time.Now()
	var mu sync.Mutex
	var done []time.Duration
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := tb.Wait(context.Background(), "k", rate, 1); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			done = append(done, time.Since(start))
			mu.Unlock()
		}()
	}
	wg.Wait()

	sort.Slice(done, func(i, j int) bool { return done[i] < done[j] })
	interval := time.Second / time.Duration(rate)
	// The last waiter leaves about n intervals in, and no two leave in the same slot.
	if last := done[len(done)-1]; last < time.Duration(n-2)*interval || last > time.Duration(n+20)*interval {
		t.Fatalf("last waiter left after %v, want about %v", last, time.Duration(n)*interval)
	}
	close := 0
	for i := 1; i < len(done); i++ {
		if done[i]-done[i-1] < interval/3 {
			close++
		}
	}
	if close > n/8 {
		t.Fatalf("%d of %d waiters left almost together: they raced for tokens instead of taking slots", close, n)
	}
}

// A waiter that gives up returns its slot, so the ones behind it are not made to
// wait for a token nobody took.
func TestTokenBucket_ACancelledWaiterReturnsItsSlot(t *testing.T) {
	tb := NewTokenBucket()
	const rate = 10.0 // one token per 100ms
	if err := tb.Wait(context.Background(), "k", rate, 1); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := tb.Wait(ctx, "k", rate, 1); err == nil {
		t.Fatal("the second wait should have been cancelled")
	}

	start := time.Now()
	if err := tb.Wait(context.Background(), "k", rate, 1); err != nil {
		t.Fatal(err)
	}
	// Without the refund this waits two intervals from the first token.
	if waited := time.Since(start); waited > 140*time.Millisecond {
		t.Fatalf("waited %v after a cancelled waiter, want about one interval", waited)
	}
}

// While reservations are queued, Allow does not hand out tokens that are owed.
func TestTokenBucket_AllowRespectsQueuedReservations(t *testing.T) {
	tb := NewTokenBucket()
	const rate = 5.0
	_ = tb.Wait(context.Background(), "k", rate, 1)
	go func() { _ = tb.Wait(context.Background(), "k", rate, 1) }()
	time.Sleep(20 * time.Millisecond) // let it reserve
	if ok, retry, _ := tb.Allow("k", rate, 1); ok || retry <= 0 {
		t.Fatalf("Allow = %v, retry %v: it spent a token a waiter had reserved", ok, retry)
	}
}

// A bucket that has refilled is the same as one never made, so it is dropped,
// and the map does not grow with every key ever seen.
func TestTokenBucket_IdleBucketsAreEvicted(t *testing.T) {
	tb := NewTokenBucket()
	for i := range 2000 {
		tb.Allow(fmt.Sprint("tenant:", i), 10, 5)
	}
	if n := tb.buckets.Len(); n != 2000 {
		t.Fatalf("%d buckets, want 2000", n)
	}
	tb.sweep(time.Now().Add(time.Minute)) // too soon: used within the idle period
	if n := tb.buckets.Len(); n != 2000 {
		t.Fatalf("%d buckets after an early sweep, want all kept", n)
	}
	tb.sweep(time.Now().Add(idleBucketTTL + time.Minute))
	if n := tb.buckets.Len(); n != 0 {
		t.Fatalf("%d idle buckets survived the sweep", n)
	}
}

// A bucket that still owes tokens is not dropped: forgetting its debt would let
// the key go over its rate.
func TestTokenBucket_ABucketInDebtIsKept(t *testing.T) {
	tb := NewTokenBucket()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	// One token per 1000 s, so 50 waiters owe far more than the idle period.
	for range 50 {
		go func() { _ = tb.Wait(ctx, "busy", 0.001, 1) }()
	}
	time.Sleep(30 * time.Millisecond)
	tb.sweep(time.Now().Add(idleBucketTTL + time.Minute))
	if n := tb.buckets.Len(); n != 1 {
		t.Fatalf("%d buckets, want the one in debt kept", n)
	}
}

// The sweep runs on its own as new keys arrive; nobody has to call it.
func TestTokenBucket_TheSweepRunsOnItsOwn(t *testing.T) {
	tb := NewTokenBucket()
	tb.Allow("old", 10, 5)
	tb.nextSweep.Store(0)
	tb.now = func() time.Time { return time.Now().Add(idleBucketTTL + time.Hour) }
	tb.Allow("new", 10, 5) // a new key triggers the due sweep
	deadline := time.After(2 * time.Second)
	for tb.buckets.Len() > 1 {
		select {
		case <-deadline:
			t.Fatalf("%d buckets: the idle one was never swept", tb.buckets.Len())
		case <-time.After(5 * time.Millisecond):
		}
	}
}
