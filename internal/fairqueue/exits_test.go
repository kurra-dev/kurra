package fairqueue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

func TestAcquire_ReleaseIsIdempotentAndHandsOn(t *testing.T) {
	// P = 1, C = 0.
	h := newHarness(t, Config{PerHost: 1, QueueWait: 5 * time.Second})
	a := h.acquire(h.d, req("a", "h"))
	b := h.acquire(h.d, req("a", "h"))
	if !a.granted() || b.finished() {
		t.Fatalf("a granted %v, b finished %v; want a holding and b waiting", a.granted(), b.finished())
	}
	h.free(a)
	a.release() // a second release must not free b's slot
	h.settle()
	if !b.granted() || h.inUse(h.d, "h") != 1 {
		t.Fatalf("b granted %v with %d in use, want b holding the one slot", b.granted(), h.inUse(h.d, "h"))
	}
	c := h.acquire(h.d, req("a", "h"))
	if c.finished() {
		t.Fatal("a third call started past the cap after a double release")
	}
	h.free(b)
	h.free(c)
	checkIdle(t, h.d)
}

// Test 13: every way out of a wait holds nothing afterwards.
func TestExits(t *testing.T) {
	// P = 1, C = 4, queue wait 5 s.
	h := newHarness(t, Config{PerHost: 1, Total: 4, QueueWait: 5 * time.Second})
	holder := h.acquire(h.d, req("a", "h"))

	cancelled := h.acquire(h.d, req("b", "h"))
	cancelled.cancel()
	<-cancelled.done
	h.settle()
	if !errors.Is(cancelled.err, context.Canceled) {
		t.Errorf("cancelled wait returned %v, want context.Canceled", cancelled.err)
	}

	timedOut := h.acquire(h.d, req("b", "h"))
	h.advance(5 * time.Second)
	if b := timedOut.busy(); b == nil || b.Reason != ReasonQueueWait || b.RetryAfter < 5*time.Second {
		t.Errorf("timed-out wait returned %v, want queue_wait with Retry-After at least the wait", timedOut.err)
	}

	// A context already done is refused before anything is taken.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.d.Acquire(ctx, req("c", "h")); !errors.Is(err, context.Canceled) {
		t.Errorf("done context returned %v", err)
	}

	h.free(holder)
	checkIdle(t, h.d)
}

// Test 13: a slot handed over as the waiter's context ends goes back, and
// on to the next waiter; the cancel that lost does nothing.
func TestExits_GrantWrittenBeforeCancelIsGivenBack(t *testing.T) {
	h := newHarness(t, Config{PerHost: 1, QueueWait: time.Minute})
	holder := h.mustSubmit(h.d, req("a", "h"))
	waiter := h.acquire(h.d, req("b", "h"))
	next := h.acquire(h.d, req("c", "h"))

	// The context ends first, but its cancel waits on the lock while the
	// holder's release hands the slot over.
	h.d.mu.Lock()
	waiter.cancel()
	holder.released.Store(true)
	h.d.tickLocked()
	h.d.finishLocked(holder)
	h.d.runLocked()
	h.d.unlock()
	<-waiter.done
	h.settle()

	if !errors.Is(waiter.err, context.Canceled) {
		t.Errorf("waiter returned %v, want context.Canceled", waiter.err)
	}
	if !next.granted() {
		t.Fatal("the slot the cancelled waiter gave back did not go to the next waiter")
	}
	h.free(next)
	checkIdle(t, h.d)
}

// Test 13: a pause or eviction that loses to a grant already written lets
// the request run.
func TestExits_PauseAfterGrantLetsItRun(t *testing.T) {
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	a := h.acquire(h.d, req("a", "h"))
	h.d.Observe("h", "", Outcome{Kind: Throttled, Status: 429, Pausable: true, RetryAfter: time.Minute})
	h.settle()
	if !a.granted() || h.inUse(h.d, "h") != 1 {
		t.Fatal("a running request was cut by a pause")
	}
	h.free(a)
	checkIdle(t, h.d)
}

// An idle host is kept for its next request, then forgotten at the hourly
// rebase, with idle service records and the host table's reference.
func TestIdleHostsSweptHourly(t *testing.T) {
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	h.free(h.acquire(h.d, req("a", "x")))
	h.d.mu.Lock()
	kept := len(h.d.hosts)
	h.d.mu.Unlock()
	if kept != 1 {
		t.Fatalf("%d hosts kept after the release, want the idle one", kept)
	}
	h.advance(rebaseEvery)
	h.free(h.acquire(h.d, req("b", "y")))
	h.d.mu.Lock()
	_, x := h.d.hosts["x"]
	_, a := h.d.tenants["a"]
	h.d.mu.Unlock()
	if x || a {
		t.Errorf("after an hour idle: host x kept %v, tenant a kept %v; want both forgotten", x, a)
	}
	h.table.mu.Lock()
	refs := h.table.hosts["x"].refs.Load()
	h.table.mu.Unlock()
	if refs != 0 {
		t.Errorf("host x still referenced %d times", refs)
	}
	checkIdle(t, h.d)
}

// Test 13: with a queue wait of 0, what can't start now is refused.
func TestExits_QueueWaitZero(t *testing.T) {
	h := newHarness(t, Config{PerHost: 1})
	a := h.acquire(h.d, req("a", "h"))
	b := h.acquire(h.d, req("b", "h"))
	if !a.granted() {
		t.Fatalf("first call: %v", a.err)
	}
	if bb := b.busy(); bb == nil || bb.Reason != ReasonQueueWait {
		t.Fatalf("second call: %v, want queue_wait at once", b.err)
	}
	h.free(a)
	checkIdle(t, h.d)
}

// Test 14: caps of 0.
func TestCapsOfZero(t *testing.T) {
	t.Run("both zero returns at once, pause and breaker still apply", func(t *testing.T) {
		h := newHarness(t, Config{QueueWait: 5 * time.Second})
		var calls []*call
		for range 100 {
			c := h.acquire(h.d, req("a", "h"))
			if !c.granted() {
				t.Fatalf("call with no caps: %v", c.err)
			}
			calls = append(calls, c)
		}
		h.d.Observe("h", "", Outcome{Kind: Throttled, Status: 429, Pausable: true, RetryAfter: 10 * time.Second})
		if b := h.acquire(h.d, req("a", "h")).busy(); b == nil || b.Reason != ReasonUpstreamBackoff || b.Status != 429 {
			t.Errorf("paused host without caps: %+v", b)
		}
		for range breakerFailures {
			h.d.Observe("g", "", Outcome{Kind: Failed})
		}
		if b := h.acquire(h.d, req("a", "g")).busy(); b == nil || b.Reason != ReasonUpstreamUnavailable {
			t.Errorf("broken host without caps: %+v", b)
		}
		for _, c := range calls {
			c.release()
		}
		checkIdle(t, h.d)
	})
	t.Run("P zero leaves only the total", func(t *testing.T) {
		h := newHarness(t, Config{Total: 4, QueueWait: 5 * time.Second})
		h.d.SetTenantCount(1)
		var calls []*call
		for i := range 5 {
			c := h.acquire(h.d, req("a", []string{"x", "y"}[i%2]))
			calls = append(calls, c)
		}
		if h.inUse(h.d, "") != 4 || calls[4].finished() {
			t.Fatalf("%d in use, fifth finished %v; want the total of 4 to bind", h.inUse(h.d, ""), calls[4].finished())
		}
		h.free(calls[0])
		if !calls[4].granted() {
			t.Fatal("the fifth call did not start once a slot freed")
		}
		for _, c := range calls[1:] {
			h.free(c)
		}
		checkIdle(t, h.d)
	})
	t.Run("C zero leaves only the host cap", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 2, QueueWait: 5 * time.Second})
		h.d.SetTenantCount(1)
		var calls []*call
		for i := range 6 {
			calls = append(calls, h.acquire(h.d, req("a", []string{"x", "y", "z"}[i%3])))
		}
		if h.inUse(h.d, "") != 6 {
			t.Fatalf("%d in use across three hosts with P = 2, want 6", h.inUse(h.d, ""))
		}
		for _, c := range calls {
			h.free(c)
		}
		checkIdle(t, h.d)
	})
}

// Under the race detector, many goroutines acquiring, cancelling and
// releasing on the real clock leave nothing held or queued.
func TestAcquire_NoLeaksUnderContention(t *testing.T) {
	d := New(eventclock.Real{}, Config{PerHost: 8, Total: 12, QueueWait: 20 * time.Millisecond})
	var wg sync.WaitGroup
	for g := range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				ctx, cancel := context.WithCancel(context.Background())
				if i%7 == 0 {
					cancel()
				}
				r := Request{
					Tenant:    []string{"a", "b", "c", "d"}[g%4],
					Principal: []string{"p", "q"}[i%2],
					Mirror:    []string{"m", "n", "o"}[i%3],
					Host:      []string{"x", "y"}[(g+i)%2],
					Waiters:   waiters(int32(i % 2)),
				}
				release, err := d.Acquire(ctx, r)
				if err == nil {
					if i%11 == 0 {
						d.Observe(r.Host, "", Outcome{Kind: OK})
					}
					time.Sleep(time.Duration(i%3) * 100 * time.Microsecond)
					release()
					release()
				}
				cancel()
			}
		}()
	}
	wg.Wait()
	checkInvariants(t, d)
	checkIdle(t, d)
}
