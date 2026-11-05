package fairqueue

import (
	"testing"
	"time"
)

func throttle(ra time.Duration) Outcome {
	return Outcome{Kind: Throttled, Status: 429, Pausable: true, RetryAfter: ra}
}

// Test 20: a pause refuses every queued request of that caller on the host
// at once, with the remaining window, and dispatches nothing for it until
// the window ends; other callers and hosts carry on, on both dispatchers
// sharing the table; a burst of 429s escalates once.
func TestPause(t *testing.T) {
	// P = 2 per host, C = 0, queue wait 1 minute; metadata shares the table.
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	meta := h.second(Config{PerHost: 2, QueueWait: time.Minute})
	h.d.SetTenantCount(1)
	meta.SetTenantCount(1)
	anon := func(host string) Request { return Request{Tenant: "a", Principal: "p", Mirror: "m", Host: host} }
	cred := func(host string) Request {
		return Request{Tenant: "b", Principal: "p", Mirror: "m", Host: host, Caller: "cred"}
	}
	run := []*call{h.acquire(h.d, anon("x")), h.acquire(h.d, anon("x"))}
	h.acquire(meta, anon("x"))
	h.acquire(meta, anon("x")) // fills meta's x
	queued := []*call{h.acquire(h.d, anon("x")), h.acquire(meta, anon("x"))}
	qCred := h.acquire(h.d, cred("x"))
	other := h.acquire(h.d, anon("y"))

	h.advance(time.Second)
	h.d.Observe("x", "", throttle(30*time.Second))
	h.settle()
	for i, c := range queued {
		b := c.busy()
		if b == nil || b.Reason != ReasonUpstreamBackoff || b.Status != 429 || b.RetryAfter != 30*time.Second {
			t.Errorf("queued anonymous %d ended with %v, want upstream_backoff 429 after 30s", i, c.err)
		}
	}
	if qCred.finished() {
		t.Errorf("a credentialed request on the paused host ended: %v", qCred.err)
	}
	if !other.granted() || !run[0].granted() {
		t.Error("another host's request, or a running one, was touched")
	}
	h.advance(10 * time.Second)
	b := h.acquire(h.d, anon("x")).busy()
	if b == nil || b.Reason != ReasonUpstreamBackoff || b.RetryAfter != 20*time.Second {
		t.Errorf("arrival 10 s in: %+v, want upstream_backoff after the remaining 20 s", b)
	}
	// A slot frees: only the credentialed request may take it.
	h.free(run[0])
	if !qCred.granted() {
		t.Error("the credentialed request did not take the freed slot")
	}
	h.advance(20 * time.Second)
	after := h.acquire(h.d, anon("x"))
	if after.busy() != nil {
		t.Errorf("arrival after the window: %v", after.err)
	}

	// Without a Retry-After the window follows the schedule, escalating once
	// per window however many 429s arrive in it.
	for range 5 {
		h.d.Observe("z", "", throttle(0))
	}
	if b := h.acquire(h.d, anon("z")).busy(); b == nil || b.RetryAfter != defaultBackoff {
		t.Errorf("after a burst of 429s: %+v, want the first window of %s", b, defaultBackoff)
	}
	h.advance(defaultBackoff)
	h.d.Observe("z", "", throttle(0))
	if b := h.acquire(h.d, anon("z")).busy(); b == nil || b.RetryAfter != 2*defaultBackoff {
		t.Errorf("after the next window's 429: %+v, want %s", b, 2*defaultBackoff)
	}
	// A call that doesn't honour throttling pauses nothing.
	h.d.Observe("w", "", Outcome{Kind: Throttled, Status: 429})
	if b := h.acquire(h.d, anon("w")).busy(); b != nil {
		t.Errorf("a non-pausable 429 paused the host: %+v", b)
	}
	if got := h.table.Stats().Paused; got != 1 {
		t.Errorf("%d hosts paused, want z alone", got)
	}
}

// A pause another replica published is kept as given, capped, and never
// shortens a longer one.
func TestPause_Published(t *testing.T) {
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	h.table.SetPause("x", "", 503, start.Add(time.Hour), 0)
	if b := h.acquire(h.d, req("a", "x")).busy(); b == nil || b.Status != 503 || b.RetryAfter != maxWindow {
		t.Errorf("published pause: %+v, want 503 capped at %s", b, maxWindow)
	}
	h.table.SetPause("x", "", 503, start.Add(time.Minute), 0)
	if b := h.acquire(h.d, req("a", "x")).busy(); b == nil || b.RetryAfter != maxWindow {
		t.Errorf("a shorter published pause replaced a longer one: %+v", b)
	}
}

// A published pause's level is taken when higher, without a step of its own
// or a second jitter, so the next window opened here is one level up; a
// lower level, or none, leaves the schedule as it is; and a success after
// the window starts it over, as it does an own level.
func TestPause_PublishedLevel(t *testing.T) {
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	h.table.jitter = func() float64 { return 1 }
	var heard []Pause
	h.table.OnPause(func(p Pause) { heard = append(heard, p) })
	window := func(level int) time.Duration {
		d := defaultBackoff << (level - 1)
		return d + d/5
	}

	h.d.Observe("x", "", throttle(0))
	if len(heard) != 1 || heard[0].Level != 1 || !heard[0].Until.Equal(start.Add(window(1))) {
		t.Fatalf("heard %+v, want the first level's window", heard)
	}

	h.table.SetPause("y", "", 429, start.Add(10*time.Second), 3)
	if b := h.acquire(h.d, req("a", "y")).busy(); b == nil || b.RetryAfter != 10*time.Second {
		t.Fatalf("published level-3 pause: %+v, want 10 s as given, jittered by its publisher alone", b)
	}
	h.d.Observe("y", "", throttle(0))
	if len(heard) != 1 {
		t.Fatalf("heard %+v of a throttle inside a published pause", heard[1:])
	}
	h.table.SetPause("y", "", 429, start.Add(5*time.Second), 1)
	h.table.SetPause("y", "", 429, start.Add(5*time.Second), 0)
	h.advance(10 * time.Second)
	h.d.Observe("y", "", throttle(0))
	if len(heard) != 2 || heard[1].Level != 4 || !heard[1].Until.Equal(h.clk.Now().Add(window(4))) {
		t.Fatalf("heard %+v, want y's next window at level 4", heard[1:])
	}

	// Taken while this replica's own longer window is open: the window stays,
	// the level rises.
	h.table.SetPause("y", "", 429, h.clk.Now().Add(time.Second), 6)
	if b := h.acquire(h.d, req("a", "y")).busy(); b == nil || b.RetryAfter != window(4) {
		t.Fatalf("a shorter published pause replaced the open one: %+v", b)
	}
	h.advance(window(4))
	h.d.Observe("y", "", throttle(0))
	if got := heard[len(heard)-1]; got.Level != 7 {
		t.Fatalf("heard %+v, want level 7 after a published 6", got)
	}

	// A success outside a window starts an adopted level over.
	h.table.SetPause("z", "", 429, h.clk.Now().Add(time.Second), 5)
	h.advance(time.Second)
	h.d.Observe("z", "", Outcome{Kind: OK})
	h.d.Observe("z", "", throttle(0))
	if got := heard[len(heard)-1]; got.Host != "z" || got.Level != 1 {
		t.Fatalf("heard %+v, want z's first level after a success", got)
	}
}

// OnPause hears of each window a throttle opens, capped, and not of one that
// grows, a throttle inside one, or one SetPause opens; a window SetPause
// opened doesn't escalate the schedule.
func TestPause_OnPause(t *testing.T) {
	h := newHarness(t, Config{PerHost: 2, QueueWait: time.Minute})
	var heard []Pause
	h.table.OnPause(func(p Pause) { heard = append(heard, p) })

	h.d.Observe("x", "cred", throttle(time.Hour))
	h.d.Observe("x", "cred", throttle(0))
	h.d.Observe("x", "cred", throttle(2*time.Hour))
	want := Pause{Host: "x", Caller: "cred", Status: 429, Until: start.Add(maxWindow), Level: 1}
	if len(heard) != 1 || heard[0] != want {
		t.Fatalf("heard %+v, want only %+v", heard, want)
	}

	h.table.SetPause("y", "", 503, start.Add(time.Minute), 0)
	h.d.Observe("y", "", throttle(0))
	if len(heard) != 1 {
		t.Fatalf("heard %+v of a published pause or a throttle inside it", heard[1:])
	}
	h.advance(time.Minute)
	h.d.Observe("y", "", throttle(0))
	if b := h.acquire(h.d, req("a", "y")).busy(); b == nil || b.RetryAfter != defaultBackoff {
		t.Errorf("the first window after a published one: %+v, want %s", b, defaultBackoff)
	}
	if len(heard) != 2 || heard[1].Host != "y" || !heard[1].Until.Equal(h.clk.Now().Add(defaultBackoff)) {
		t.Errorf("heard %+v, want the window y's own throttle opened", heard)
	}
}

// Test 21: the breaker.
func TestBreaker(t *testing.T) {
	// P = 4, C = 0, queue wait 1 minute.
	h := newHarness(t, Config{PerHost: 4, QueueWait: time.Minute})
	meta := h.second(Config{PerHost: 4, QueueWait: time.Minute})
	h.d.SetTenantCount(1)
	meta.SetTenantCount(1)
	var running []*call
	for range 4 {
		running = append(running, h.acquire(h.d, req("a", "x")))
	}
	queued := h.acquire(h.d, req("a", "x"))
	for range breakerFailures - 1 {
		h.d.Observe("x", "", Outcome{Kind: Failed})
	}
	if queued.finished() {
		t.Fatal("four failures opened the breaker")
	}
	h.d.Observe("x", "", Outcome{Kind: Failed})
	h.settle()
	if b := queued.busy(); b == nil || b.Reason != ReasonUpstreamUnavailable || b.RetryAfter != breakerWindow {
		t.Fatalf("queued request: %v, want upstream_unavailable after %s", queued.err, breakerWindow)
	}
	if b := h.acquire(meta, req("a", "x")).busy(); b == nil || b.Reason != ReasonUpstreamUnavailable {
		t.Errorf("the other dispatcher's arrival: %+v, want upstream_unavailable", b)
	}
	if s := h.table.Stats(); s.Open != 1 {
		t.Errorf("stats %+v, want one host open", s)
	}
	for _, c := range running {
		h.free(c)
	}

	// Half-open: one probe, across both dispatchers.
	h.advance(breakerWindow)
	if s := h.table.Stats(); s.HalfOpen != 1 {
		t.Errorf("stats %+v, want one host half-open", s)
	}
	probe := h.acquire(h.d, req("a", "x"))
	held := h.acquire(meta, req("a", "x"))
	held2 := h.acquire(h.d, req("a", "x"))
	if !probe.granted() || held.finished() || held2.finished() {
		t.Fatalf("probe %v, others finished %v %v: want exactly one probe", probe.granted(), held.finished(), held2.finished())
	}
	h.d.Observe("x", "", Outcome{Kind: Failed})
	h.settle()
	for _, c := range []*call{held, held2} {
		if b := c.busy(); b == nil || b.Reason != ReasonUpstreamUnavailable || b.RetryAfter != 2*breakerWindow {
			t.Errorf("after a failed probe: %v, want upstream_unavailable after %s", c.err, 2*breakerWindow)
		}
	}
	h.free(probe)

	// A probe that ends with no outcome frees the probe for another.
	h.advance(2 * breakerWindow)
	p1 := h.acquire(meta, req("a", "x"))
	p2 := h.acquire(h.d, req("a", "x"))
	if !p1.granted() || p2.finished() {
		t.Fatal("want one probe")
	}
	h.free(p1)
	if !p2.granted() {
		t.Fatal("a probe released without an outcome did not let another go")
	}
	h.d.Observe("x", "", Outcome{Kind: OK})
	h.settle()
	more := []*call{h.acquire(h.d, req("a", "x")), h.acquire(meta, req("a", "x"))}
	for _, c := range more {
		if !c.granted() {
			t.Errorf("after a probe succeeded: %v, want the breaker closed", c.err)
		}
	}
	if s := h.table.Stats(); s.Open != 0 || s.HalfOpen != 0 {
		t.Errorf("stats %+v, want every host closed", s)
	}
}

// Test 21: while the total binds, a dead host takes at most ⌈C/2⌉.
func TestBreaker_DeadHostShare(t *testing.T) {
	// C = 8 (7 for holders, share 4); both hosts P = 8.
	h := newHarness(t, Config{PerHost: 8, Total: 8})
	h.d.SetTenantCount(2)
	var live []*entry
	h.batch(h.d, func() {
		h.submitN(h.d, req("a", "dead"), 15)
		live = h.submitN(h.d, req("b", "live"), 15)
	})
	if got := h.inUse(h.d, "dead"); got > 4 {
		t.Fatalf("the dead host holds %d, want at most 4", got)
	}
	for range 20 {
		run := h.running(h.d, live)
		if len(run) == 0 {
			break
		}
		run[0].release()
		if got := h.inUse(h.d, "dead"); got > 4 {
			t.Fatalf("the dead host holds %d after a live release, want at most 4", got)
		}
	}
	checkInvariants(t, h.d)
}

// Test 22: AIMD.
func TestAdaptiveCap(t *testing.T) {
	// Artifact P = 16, metadata P = 8, sharing the multiplier.
	h := newHarness(t, Config{PerHost: 16})
	meta := h.second(Config{PerHost: 8})
	h.d.SetTenantCount(1)
	run := h.submitN(h.d, req("a", "x"), 16)
	effective := func(d *Dispatcher) int {
		d.mu.Lock()
		defer d.mu.Unlock()
		if hq := d.hosts["x"]; hq != nil {
			return hq.pEff
		}
		return -1
	}
	metaRun := h.mustSubmit(meta, req("a", "x"))

	h.d.Observe("x", "", Outcome{Kind: Throttled, Status: 503})
	if effective(h.d) != 8 || effective(meta) != 4 {
		t.Fatalf("after a 503: caps %d and %d, want 8 and 4", effective(h.d), effective(meta))
	}
	h.d.Observe("x", "", Outcome{Kind: Failed, Timeout: true})
	if effective(h.d) != 8 {
		t.Errorf("a second loss in the period cut again, to %d", effective(h.d))
	}
	if got := h.inUse(h.d, "x"); got != 16 {
		t.Errorf("%d running after the cut, want all 16 kept", got)
	}
	extra := h.mustSubmit(h.d, req("a", "x"))
	for _, e := range run[:8] {
		e.release()
	}
	if h.state(h.d, extra) != stateWaiting {
		t.Error("a request started while running fetches were still above the cut cap")
	}
	run[8].release()
	if h.state(h.d, extra) != stateGranted {
		t.Error("a request did not start once below the cut cap")
	}
	h.d.Observe("x", "", Outcome{Kind: Throttled, Status: 429})
	h.advance(aimdPeriod)
	if effective(h.d) != 8 {
		t.Errorf("a 429 cut the cap to %d", effective(h.d))
	}
	for range 6 {
		h.d.Observe("x", "", Outcome{Kind: Failed, Timeout: true})
		h.advance(aimdPeriod)
	}
	if effective(h.d) != 1 || effective(meta) != 1 {
		t.Errorf("caps %d and %d after many losses, want the floors 1 and 1", effective(h.d), effective(meta))
	}

	// Recovery: each period spent at the cap without loss doubles it back
	// towards the full cap, the last that held.
	h.d.Observe("x", "", Outcome{Kind: OK}) // a period with loss ends
	h.advance(aimdPeriod)
	h.d.Observe("x", "", Outcome{Kind: OK})
	if effective(h.d) != 2 {
		t.Errorf("cap %d after a period at the cap without loss, want 2", effective(h.d))
	}
	h.advance(aimdPeriod)
	h.d.Observe("x", "", Outcome{Kind: OK})
	if effective(h.d) != 4 {
		t.Errorf("cap %d after a second period at the cap, want 4", effective(h.d))
	}
	// Everything ends: the period it ended in was at the cap, the next isn't.
	for _, e := range append(run[9:], extra, metaRun) {
		e.release()
	}
	h.advance(aimdPeriod)
	h.d.Observe("x", "", Outcome{Kind: OK})
	h.advance(aimdPeriod)
	h.d.Observe("x", "", Outcome{Kind: OK})
	h.table.mu.Lock()
	m := h.table.hosts["x"].m.Load()
	h.table.mu.Unlock()
	if want := int64(8 * (mOne / 16)); m != want {
		t.Errorf("multiplier %d/16 after a period off the cap, want 8/16", m*16/mOne)
	}
	checkIdle(t, h.d)
	checkIdle(t, meta)
}

// A loss while the cap doubles back makes the cap it falls to the one that
// held: it then grows a slot at a time, not by doubling again.
func TestAdaptiveCapLossWhileDoubling(t *testing.T) {
	h := newHarness(t, Config{PerHost: 16})
	h.d.SetTenantCount(1)
	run := h.submitN(h.d, req("a", "x"), 16)
	effective := func() int {
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		return h.d.hosts["x"].pEff
	}
	for range 4 {
		h.d.Observe("x", "", Outcome{Kind: Throttled, Status: 503})
		h.advance(aimdPeriod)
	}
	h.d.Observe("x", "", Outcome{Kind: OK}) // the last period with loss ends
	if effective() != 1 {
		t.Fatalf("cap %d after four cuts, want 1", effective())
	}
	for _, want := range []int{2, 4, 8} {
		h.advance(aimdPeriod)
		h.d.Observe("x", "", Outcome{Kind: OK})
		if effective() != want {
			t.Fatalf("cap %d while doubling back, want %d", effective(), want)
		}
	}
	h.d.Observe("x", "", Outcome{Kind: Throttled, Status: 503})
	if effective() != 4 {
		t.Fatalf("cap %d after a loss at 8, want 4", effective())
	}
	h.advance(aimdPeriod)
	h.d.Observe("x", "", Outcome{Kind: OK}) // the period with loss ends
	for _, want := range []int{5, 6} {
		h.advance(aimdPeriod)
		h.d.Observe("x", "", Outcome{Kind: OK})
		if effective() != want {
			t.Errorf("cap %d after a clean period past the loss, want %d", effective(), want)
		}
	}
	for _, e := range run {
		e.release()
	}
	checkIdle(t, h.d)
}

// Test 23: SetReplicas divides a cluster-wide cap and dispatches at once.
func TestClusterCap(t *testing.T) {
	h := newHarness(t, Config{PerHost: 64, Limits: map[string]HostLimit{"x": {ClusterMaxInflight: 12}}})
	h.d.SetTenantCount(1)
	cap := func() int {
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		return h.d.hosts["x"].pCfg
	}
	h.d.SetReplicas(3)
	es := h.submitN(h.d, req("a", "x"), 10)
	if cap() != 4 || h.inUse(h.d, "x") != 4 {
		t.Fatalf("with 3 replicas: cap %d, %d running; want 4 and 4", cap(), h.inUse(h.d, "x"))
	}
	h.d.SetReplicas(5)
	if cap() != 3 {
		t.Errorf("with 5 replicas: cap %d, want ⌈12/5⌉ = 3", cap())
	}
	h.d.SetReplicas(2)
	if cap() != 6 || h.inUse(h.d, "x") != 6 {
		t.Errorf("with 2 replicas: cap %d, %d running; want 6 and 6, dispatched at once", cap(), h.inUse(h.d, "x"))
	}
	h.d.SetReplicas(0)
	if cap() != 12 {
		t.Errorf("with no count: cap %d, want 12", cap())
	}
	_ = es
	checkInvariants(t, h.d)
}
