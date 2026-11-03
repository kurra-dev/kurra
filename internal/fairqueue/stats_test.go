package fairqueue

import (
	"errors"
	"testing"
	"time"
)

// A lane keeps an eighth of each host's configured cap, at least one, out of
// the dispatcher, and none below a cap of two.
func TestLane(t *testing.T) {
	for _, tc := range []struct{ p, lane int }{{0, 0}, {1, 0}, {2, 1}, {8, 1}, {16, 2}, {64, 8}} {
		if got := LaneOf(tc.p); got != tc.lane {
			t.Errorf("LaneOf(%d) = %d, want %d", tc.p, got, tc.lane)
		}
	}
	// P = 16 per host with a lane; host y's own cap is 8.
	h := newHarness(t, Config{PerHost: 16, Lane: true, Limits: map[string]HostLimit{"y": {MaxInflight: 8}}})
	if got := h.d.ConfiguredCap("x"); got != 16 {
		t.Fatalf("ConfiguredCap = %d, want the whole 16", got)
	}
	var calls []*call
	for range 15 {
		calls = append(calls, h.acquire(h.d, req("a", "x")))
	}
	granted := 0
	for _, c := range calls {
		if c.granted() {
			granted++
		}
	}
	if granted != 14 {
		t.Fatalf("granted %d of x's 16, want 14 with 2 in the lane", granted)
	}
	if got := h.d.ConfiguredCap("y") - LaneOf(h.d.ConfiguredCap("y")); got != 7 {
		t.Fatalf("y's dispatcher cap = %d, want 7", got)
	}
}

// The gauges and counters follow what the dispatcher does, read without its
// lock.
func TestStats(t *testing.T) {
	// P = 2 per host, C = 0, two tenants known: a tenant's host ceiling is 1.
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	h.d.SetTenantCount(2)
	a1 := h.acquire(h.d, req("a", "x"))
	a2 := h.acquire(h.d, req("a", "x"))
	if s := h.d.Stats(); s.Executing != 1 || s.Waiting != 1 || s.ActiveTenants != 1 || s.CeilingHolds != 1 {
		t.Fatalf("one held, one past the ceiling: %+v", s)
	}
	b := h.acquire(h.d, req("b", "x"))
	if s := h.d.Stats(); s.Executing != 2 || s.ActiveTenants != 2 || s.ReserveStarts != 1 {
		t.Fatalf("a light tenant through the host's reserve: %+v", s)
	}
	h.free(a1)
	if !a2.granted() {
		t.Fatalf("a's queued request: %v", a2.err)
	}
	h.free(a2)
	h.free(b)
	if s := h.d.Stats(); s.Executing != 0 || s.Waiting != 0 || s.ActiveTenants != 0 {
		t.Fatalf("idle: %+v", s)
	}

	h.d.Observe("x", "", Outcome{Kind: Failed, Status: 503})
	if s := h.table.Stats(); s.AIMDReductions != 1 {
		t.Fatalf("a 503 halved the cap %d times, want 1", s.AIMDReductions)
	}
}

// Refusal answers a call outside every dispatcher from the host's state: a
// paused caller, and a breaker open or half-open, whose probe goes through a
// dispatcher.
func TestHostTableRefusal(t *testing.T) {
	h := newHarness(t, Config{PerHost: 4})
	if err := h.table.Refusal("x", "", true); err != nil {
		t.Fatalf("an unknown host refused: %v", err)
	}
	h.d.Observe("x", "", throttle(30*time.Second))
	var b *Busy
	if err := h.table.Refusal("x", "", true); !errors.As(err, &b) || b.Reason != ReasonUpstreamBackoff || b.Status != 429 {
		t.Fatalf("paused caller: %v", err)
	}
	if err := h.table.Refusal("x", "", false); err != nil {
		t.Fatalf("a call that is not pausable refused: %v", err)
	}
	if err := h.table.Refusal("x", "cred", true); err != nil {
		t.Fatalf("another caller refused: %v", err)
	}
	for range breakerFailures {
		h.d.Observe("y", "", Outcome{Kind: Failed})
	}
	if err := h.table.Refusal("y", "cred", false); !errors.As(err, &b) || b.Reason != ReasonUpstreamUnavailable {
		t.Fatalf("open breaker: %v", err)
	}
	h.advance(breakerWindow)
	if err := h.table.Refusal("y", "cred", true); !errors.As(err, &b) || b.Reason != ReasonUpstreamUnavailable {
		t.Fatalf("half-open breaker: %v", err)
	}
	h.d.Observe("y", "", Outcome{Kind: OK})
	if err := h.table.Refusal("y", "cred", true); err != nil {
		t.Fatalf("closed breaker: %v", err)
	}
}

// A request that does not honour throttling is not held back by a pause, on
// arrival or queued, while the breaker still refuses it.
func TestUnpausedRequests(t *testing.T) {
	// P = 1 per host, C = 0, queue wait 1 minute.
	h := newHarness(t, Config{PerHost: 1, QueueWait: time.Minute})
	h.d.SetTenantCount(1)
	unpaused := req("a", "x")
	unpaused.Unpaused = true
	held := h.acquire(h.d, req("a", "x"))
	queued := h.acquire(h.d, unpaused)
	h.d.Observe("x", "", throttle(30*time.Second))
	h.settle()
	if queued.finished() {
		t.Fatalf("a queued unpaused request ended in the pause: %v", queued.err)
	}
	if b := h.acquire(h.d, req("a", "x")).busy(); b == nil || b.Reason != ReasonUpstreamBackoff {
		t.Fatalf("a paused arrival: %+v", b)
	}
	h.free(held)
	if !queued.granted() {
		t.Fatalf("the unpaused request did not take the freed slot: %v", queued.err)
	}
	h.free(queued)
	for range breakerFailures {
		h.d.Observe("x", "", Outcome{Kind: Failed})
	}
	if b := h.acquire(h.d, unpaused).busy(); b == nil || b.Reason != ReasonUpstreamUnavailable {
		t.Fatalf("an unpaused arrival at an open breaker: %+v", b)
	}
}
