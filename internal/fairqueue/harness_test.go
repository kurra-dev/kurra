package fairqueue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// harness is a dispatcher on a fake clock, with no jitter.
type harness struct {
	t     testing.TB
	clk   *eventclock.Fake
	table *HostTable
	d     *Dispatcher
}

func newHarness(t testing.TB, cfg Config) *harness {
	t.Helper()
	clk := eventclock.NewFake(start)
	table := cfg.Hosts
	if table == nil {
		table = NewHostTable(clk)
		table.jitter = func() float64 { return 0 }
		cfg.Hosts = table
	}
	return &harness{t: t, clk: clk, table: table, d: New(clk, cfg)}
}

// second is a dispatcher sharing h's clock and host table.
func (h *harness) second(cfg Config) *Dispatcher {
	cfg.Hosts = h.table
	return New(h.clk, cfg)
}

func req(tenant, host string) Request {
	return Request{Tenant: tenant, Principal: tenant + "-p", Mirror: "m", Host: host}
}

// call is an Acquire running on a counted goroutine.
type call struct {
	done    chan struct{}
	release func()
	err     error
	cancel  context.CancelFunc
}

// acquire starts an Acquire on d and returns once it has a slot, a refusal
// or blocks.
func (h *harness) acquire(d *Dispatcher, r Request) *call {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := &call{done: make(chan struct{}), cancel: cancel}
	h.clk.Go(func() {
		c.release, c.err = d.Acquire(ctx, r)
		close(c.done)
	})
	h.settle()
	return c
}

func (h *harness) settle() {
	h.t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.clk.Settle()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		h.t.Fatal("the clock never settled")
	}
}

func (h *harness) advance(d time.Duration) {
	h.t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.clk.Advance(d)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		h.t.Fatal("the clock never settled")
	}
}

func (c *call) finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *call) granted() bool { return c.finished() && c.err == nil }

func (c *call) busy() *Busy {
	if !c.finished() {
		return nil
	}
	var b *Busy
	if errors.As(c.err, &b) {
		return b
	}
	return nil
}

// free releases c's slot and lets what it wakes run.
func (h *harness) free(c *call) {
	h.t.Helper()
	if !c.granted() {
		h.t.Fatalf("free of a call that holds nothing: %v", c.err)
	}
	c.release()
	h.settle()
}

// submit queues r without a goroutine: the entry has no queue wait, and its
// state shows whether it started.
func (h *harness) submit(d *Dispatcher, r Request) (*entry, error) {
	hs := d.table.ref(r.Host)
	d.lock()
	defer d.unlock()
	d.tickLocked()
	return d.submitLocked(r, hs)
}

// batch queues what fn submits, then dispatches it all at once.
func (h *harness) batch(d *Dispatcher, fn func()) {
	d.mu.Lock()
	d.deferRuns = true
	d.mu.Unlock()
	fn()
	d.lock()
	d.deferRuns = false
	d.tickLocked()
	d.runLocked()
	d.unlock()
}

func (h *harness) mustSubmit(d *Dispatcher, r Request) *entry {
	h.t.Helper()
	e, err := h.submit(d, r)
	if err != nil {
		h.t.Fatalf("submit %+v: %v", r, err)
	}
	return e
}

func (h *harness) state(d *Dispatcher, e *entry) entryState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return e.state
}

// held is what tenant holds on host, or across hosts for host "".
func (h *harness) held(d *Dispatcher, tenant, host string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.tenants[tenant]
	if t == nil {
		return 0
	}
	if host == "" {
		return t.held
	}
	if th := t.hosts[host]; th != nil {
		return th.held
	}
	return 0
}

func (h *harness) inUse(d *Dispatcher, host string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if host == "" {
		return d.inUse
	}
	if hq := d.hosts[host]; hq != nil {
		return hq.inUse
	}
	return 0
}

// checkIdle fails unless d holds and queues nothing, through its gauges and
// its own structures.
func checkIdle(t testing.TB, d *Dispatcher) {
	t.Helper()
	if s := d.Stats(); s.Waiting != 0 || s.Executing != 0 {
		t.Errorf("gauges %+v, want nothing waiting or executing", s)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inUse != 0 || d.queued != 0 || d.startable != 0 || len(d.scan) != 0 || len(d.orphaned) != 0 {
		t.Errorf("inUse %d queued %d startable %d scan %d orphaned %d, want all 0",
			d.inUse, d.queued, d.startable, len(d.scan), len(d.orphaned))
	}
	for key, hq := range d.hosts {
		if hq.inUse != 0 || hq.queued != 0 || hq.contrib != 0 || hq.capped || len(hq.ths) != 0 || hq.local.Len() != 0 || hq.nOrphans != 0 {
			t.Errorf("idle host %s keeps state: %+v", key, hq)
		}
	}
	for id, tn := range d.tenants {
		if tn.held != 0 || tn.queued != 0 {
			t.Errorf("tenant %q holds %d and queues %d", id, tn.held, tn.queued)
		}
		for host, th := range tn.hosts {
			if th.active || th.held != 0 || th.queued != 0 || th.waiting != 0 || len(th.principals) != 0 || len(th.mirrorHeld) != 0 {
				t.Errorf("tenant %q on %s still active: %+v", id, host, th)
			}
		}
	}
}

// checkInvariants compares d's incremental counts and heaps with a recount.
func checkInvariants(t testing.TB, d *Dispatcher) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	inUse, queued, startable := 0, 0, 0
	for key, hq := range d.hosts {
		hin, hq2 := 0, 0
		for th := range hq.ths {
			if !th.active || th.hq != hq {
				t.Fatalf("host %s lists an inactive flow", key)
			}
			hin += th.held
			hq2 += th.queued
			w := 0
			for _, p := range th.principals {
				for _, f := range p.fifos {
					n := 0
					for e := f.head; e != nil; e = e.next {
						n++
						if e.state != stateWaiting || e.f != f {
							t.Fatalf("entry %d in a FIFO in state %d", e.seq, e.state)
						}
					}
					if n != f.n || n == 0 {
						t.Fatalf("FIFO counts %d, holds %d", f.n, n)
					}
					w += n
				}
			}
			if w != th.waiting {
				t.Fatalf("flow counts %d waiting, holds %d", th.waiting, w)
			}
			want := th.waiting > 0 && !d.atCeilingLocked(th)
			if (th.localIdx >= 0) != want || (th.totalIdx >= 0) != want {
				t.Fatalf("flow of %q on %s in heaps %v, want %v", th.t.id, key, th.localIdx >= 0, want)
			}
		}
		for e := hq.orphanHead; e != nil; e = e.next {
			if e.state != stateOrphan {
				t.Fatalf("orphan list holds a request in state %d", e.state)
			}
		}
		if hin != hq.inUse || hq2 != hq.queued {
			t.Fatalf("host %s counts %d in use and %d queued, flows hold %d and %d", key, hq.inUse, hq.queued, hin, hq2)
		}
		for i := 1; i < len(hq.local); i++ {
			if localLess(hq.local[i], hq.local[(i-1)/2]) || totalLess(hq.total[i], hq.total[(i-1)/2]) {
				t.Fatalf("host %s heap out of order", key)
			}
		}
		want := 0
		if !hq.hs.openAt(d.nowNs) {
			want = hq.queued
			if hq.pEff > 0 {
				want = max(0, min(want, hq.pEff-d.nHost(hq)-hq.inUse))
			}
		}
		if want != hq.contrib {
			t.Fatalf("host %s contributes %d to startable, want %d", key, hq.contrib, want)
		}
		inUse += hq.inUse
		queued += hq.queued
		startable += hq.contrib
	}
	if inUse != d.inUse || queued != d.queued || startable != d.startable {
		t.Fatalf("dispatcher counts %d/%d/%d, hosts hold %d/%d/%d", d.inUse, d.queued, d.startable, inUse, queued, startable)
	}
	var sum TenantStats
	d.EachTenant(func(id string, s TenantStats) {
		var held, queued int
		if tn := d.tenants[id]; tn != nil {
			held, queued = tn.held, tn.queued
		}
		if s.Executing != int64(held) || s.Waiting != int64(queued) {
			t.Fatalf("tenant %q stats %d executing and %d waiting, holds %d and %d", id, s.Executing, s.Waiting, held, queued)
		}
		sum.ReserveStarts += s.ReserveStarts
		sum.CeilingHolds += s.CeilingHolds
		sum.OrphanDeferrals += s.OrphanDeferrals
	})
	if sum.ReserveStarts != d.reserveStarts.Load() || sum.CeilingHolds != d.ceilingHolds.Load() || sum.OrphanDeferrals != d.orphanDefers.Load() {
		t.Fatalf("tenant counters sum to %+v, dispatcher counts %d/%d/%d", sum, d.reserveStarts.Load(), d.ceilingHolds.Load(), d.orphanDefers.Load())
	}
}

func waiters(n int32) *atomic.Int32 {
	w := new(atomic.Int32)
	w.Store(n)
	return w
}
