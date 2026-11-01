package fairqueue

import (
	"errors"
	"testing"
	"time"
)

func busyOf(t *testing.T, err error) *Busy {
	t.Helper()
	var b *Busy
	if !errors.As(err, &b) {
		t.Fatalf("got %v, want a *Busy", err)
	}
	return b
}

func (h *harness) refusal(d *Dispatcher, e *entry) *Busy {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e.state != stateRefused {
		return nil
	}
	var b *Busy
	errors.As(e.err, &b)
	return b
}

// Test 11: the measured wait estimate refuses early, and sets the base
// Retry-After; a tenant without a measure is never refused early.
func TestWaitEstimate(t *testing.T) {
	// P = 1 (no reserve, ceiling 1), queue wait 5 s.
	h := newHarness(t, Config{PerHost: 1, QueueWait: 5 * time.Second})
	h.d.SetTenantCount(2)
	cur := h.mustSubmit(h.d, req("a", "x"))
	for range 2 {
		next := h.mustSubmit(h.d, req("a", "x"))
		h.advance(4 * time.Second)
		cur.release()
		if h.state(h.d, next) != stateGranted {
			t.Fatal("the next request did not start")
		}
		cur = next
	}
	h.mustSubmit(h.d, req("a", "x")) // one waiting, a turn every 4 s
	_, err := h.submit(h.d, req("a", "x"))
	if b := busyOf(t, err); b.Reason != ReasonWaitEstimate || b.RetryAfter != 8*time.Second {
		t.Errorf("refusal %+v, want wait_estimate after 8s: two turns of 4 s", b)
	}

	// b has never started on x, so has no measure.
	h.mustSubmit(h.d, req("b", "x"))
	if _, err := h.submit(h.d, req("b", "x")); err != nil {
		t.Errorf("a tenant without a measure was refused: %v", err)
	}

	// The base Retry-After is capped at a minute.
	h.d.mu.Lock()
	h.d.tenants["a"].hosts["x"].interval = 50 * time.Second
	h.d.mu.Unlock()
	_, err = h.submit(h.d, req("a", "x"))
	if b := busyOf(t, err); b.RetryAfter != maxRetryAfter {
		t.Errorf("Retry-After %s, want the cap of %s", b.RetryAfter, maxRetryAfter)
	}
	checkInvariants(t, h.d)
}

// Test 12: the bounds, and eviction.
func TestBounds(t *testing.T) {
	// P = 4 per host: (tenant, host) bound 8, tenant and host bounds 32.
	t.Run("tenant on host", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 4})
		h.d.SetTenantCount(2)
		h.submitN(h.d, req("a", "x"), 2+8) // two run at the ceiling, eight queue
		_, err := h.submit(h.d, req("a", "x"))
		if b := busyOf(t, err); b.Reason != ReasonTenantQueueFull {
			t.Errorf("refusal %+v, want tenant_queue_full", b)
		}
	})
	t.Run("tenant evicts from its longest FIFO, preferring one nobody waits on", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 4})
		h.d.SetTenantCount(2)
		var idle, newest *entry
		h.batch(h.d, func() {
			for i := range 8 {
				r := Request{Tenant: "a", Principal: "p", Mirror: "m", Host: "h1"}
				if i == 3 {
					r.Waiters = waiters(0)
					idle = h.mustSubmit(h.d, r)
					continue
				}
				newest = h.mustSubmit(h.d, r)
			}
			for _, host := range []string{"h2", "h3", "h4"} {
				for _, m := range []string{"m", "n"} {
					h.submitN(h.d, Request{Tenant: "a", Principal: "p", Mirror: m, Host: host}, 4)
				}
			}
			if got := h.d.tenants["a"].queued; got != 32 {
				t.Fatalf("a queues %d, want its bound of 32", got)
			}
			if _, err := h.submit(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m", Host: "h5"}); err != nil {
				t.Fatalf("an arrival with a shorter FIFO was refused: %v", err)
			}
			if b := h.refusal(h.d, idle); b == nil || b.Reason != ReasonEvicted {
				t.Errorf("the request nobody waited on in the longest FIFO was not evicted: %+v", b)
			}
			// Without one nobody waits on, the newest goes.
			if _, err := h.submit(h.d, Request{Tenant: "a", Principal: "p", Mirror: "n", Host: "h5"}); err != nil {
				t.Fatalf("second arrival: %v", err)
			}
			if b := h.refusal(h.d, newest); b == nil || b.Reason != ReasonEvicted {
				t.Errorf("the newest in the longest FIFO was not evicted: %+v", b)
			}
		})
		checkInvariants(t, h.d)
	})
	t.Run("tenant refuses when its FIFO is the longest", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 4})
		h.d.SetTenantCount(2)
		h.batch(h.d, func() {
			for _, host := range []string{"h1", "h2", "h3", "h4", "h5", "h6", "h7", "h8"} {
				h.submitN(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m", Host: host}, 4)
			}
			_, err := h.submit(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m", Host: "h1"})
			if b := busyOf(t, err); b.Reason != ReasonTenantQueueFull {
				t.Errorf("refusal %+v, want tenant_queue_full", b)
			}
			if got := h.d.queued; got != 32 {
				t.Errorf("%d queued after the refusal, want the 32 untouched", got)
			}
		})
	})
	t.Run("host evicts by fair share, the arrival counted", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 4})
		h.d.SetTenantCount(2)
		var as []*entry
		h.batch(h.d, func() {
			as = h.submitN(h.d, req("a", "x"), 8)
			for _, tn := range []string{"b", "c", "d"} {
				h.submitN(h.d, req(tn, "x"), 8)
			}
			// 32 queued: f = 32 / 5 = 6.4 for a fifth tenant.
			if _, err := h.submit(h.d, req("e", "x")); err != nil {
				t.Fatalf("a tenant under its fair share was refused: %v", err)
			}
			if b := h.refusal(h.d, as[7]); b == nil || b.Reason != ReasonEvicted {
				t.Errorf("a's newest was not evicted: %+v", b)
			}
			// a now queues 7, above 6.4.
			_, err := h.submit(h.d, req("a", "x"))
			if b := busyOf(t, err); b.Reason != ReasonHostQueueFull {
				t.Errorf("refusal %+v, want host_queue_full", b)
			}
		})
		checkInvariants(t, h.d)
	})
	t.Run("replica evicts by fair share, once in the narrowest scope", func(t *testing.T) {
		// P = 4 on x (host bound 32), C = 4 (replica bound 32): both full.
		h := newHarness(t, Config{PerHost: 4, Total: 4})
		h.d.SetTenantCount(2)
		h.batch(h.d, func() {
			for _, tn := range []string{"a", "b", "c", "d"} {
				h.submitN(h.d, req(tn, "x"), 8)
			}
			before := h.d.queued
			if _, err := h.submit(h.d, req("e", "x")); err != nil {
				t.Fatalf("arrival refused: %v", err)
			}
			if h.d.queued != before {
				t.Errorf("queued went from %d to %d, want one eviction for one arrival", before, h.d.queued)
			}
		})
		// Two hosts without host caps: only the replica bound.
		h2 := newHarness(t, Config{Total: 4})
		h2.d.SetTenantCount(2)
		h2.batch(h2.d, func() {
			h2.submitN(h2.d, req("a", "x"), 16)
			h2.submitN(h2.d, req("b", "y"), 16)
			if _, err := h2.submit(h2.d, req("c", "x")); err != nil {
				t.Fatalf("arrival under its share refused: %v", err)
			}
			_, err := h2.submit(h2.d, req("a", "y"))
			if b := busyOf(t, err); b.Reason != ReasonQueueFull {
				t.Errorf("refusal %+v, want queue_full", b)
			}
		})
		checkInvariants(t, h2.d)
	})
}

// Test 24: orphans.
func TestOrphans(t *testing.T) {
	// P = 8 (7 for holders, ceiling 4), C = 0.
	h := newHarness(t, Config{PerHost: 8, QueueWait: 5 * time.Second})
	h.d.SetTenantCount(2)
	z := h.submitN(h.d, req("z", "x"), 4)
	y := h.submitN(h.d, req("y", "x"), 3)
	gone := waiters(0)
	var o, a2, b1 *entry
	h.batch(h.d, func() {
		o = h.mustSubmit(h.d, Request{Tenant: "a", Principal: "a", Mirror: "m", Host: "x", Waiters: gone})
		a2 = h.mustSubmit(h.d, req("a", "x"))
		b1 = h.mustSubmit(h.d, req("b", "x"))
	})

	y[0].release()
	if h.state(h.d, o) != stateOrphan || h.state(h.d, a2) != stateGranted {
		t.Fatalf("o %d, a2 %d: want the orphan set aside while b waits, and a's next to start", h.state(h.d, o), h.state(h.d, a2))
	}
	y[1].release()
	if h.state(h.d, b1) != stateGranted || h.state(h.d, o) != stateOrphan {
		t.Fatal("b's request did not start ahead of the orphan")
	}
	y[2].release()
	if h.state(h.d, o) != stateGranted {
		t.Fatal("the orphan did not start once the host had room and nobody else waited")
	}

	// A second orphan comes back when its clients do. a has held two for a
	// while, so it isn't light, and can't take the host's reserve.
	h.advance(10 * time.Second)
	a2.release()
	o.release()
	back := waiters(0)
	var o2 *entry
	h.batch(h.d, func() {
		o2 = h.mustSubmit(h.d, Request{Tenant: "a", Principal: "a", Mirror: "m", Host: "x", Waiters: back})
		h.mustSubmit(h.d, req("b", "x"))
		h.mustSubmit(h.d, req("b", "x"))
	})
	// a, holding nothing, is picked first, but its head is orphaned and b
	// waits: b takes both free slots.
	if h.state(h.d, o2) != stateOrphan || h.held(h.d, "b", "x") != 3 {
		t.Fatalf("o2 in state %d, b holds %d; want o2 set aside and b holding 3", h.state(h.d, o2), h.held(h.d, "b", "x"))
	}
	back.Store(1)
	z[0].release()
	if h.state(h.d, o2) != stateGranted {
		t.Fatalf("o2 in state %d after its clients came back, want started", h.state(h.d, o2))
	}
	checkInvariants(t, h.d)

	// An orphan drops at its deadline.
	h3 := newHarness(t, Config{PerHost: 8, QueueWait: 5 * time.Second})
	h3.d.SetTenantCount(2)
	h3.submitN(h3.d, req("z", "x"), 4)
	h3.submitN(h3.d, req("y", "x"), 3)
	var late *call
	h3.batch(h3.d, func() {
		late = h3.acquire(h3.d, Request{Tenant: "a", Principal: "a", Mirror: "m", Host: "x", Waiters: waiters(0)})
		h3.mustSubmit(h3.d, req("b", "x"))
		h3.mustSubmit(h3.d, req("b", "x"))
	})
	// a, light, is offered the host's reserve, but its head is orphaned, so
	// b, light too, takes the slot.
	h3.d.mu.Lock()
	n := len(h3.d.orphaned)
	h3.d.mu.Unlock()
	if n != 1 || h3.held(h3.d, "b", "x") != 1 {
		t.Fatalf("%d hosts with orphans and b holding %d, want the orphan set aside and b holding 1", n, h3.held(h3.d, "b", "x"))
	}
	h3.advance(5 * time.Second)
	if b := late.busy(); b == nil || b.Reason != ReasonQueueWait {
		t.Fatalf("the orphan ended with %v, want queue_wait at its deadline", late.err)
	}
	checkInvariants(t, h3.d)
	h3.d.mu.Lock()
	n = len(h3.d.orphaned)
	h3.d.mu.Unlock()
	if n != 0 {
		t.Error("the dropped orphan is still listed")
	}
}
