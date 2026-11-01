package fairqueue

import (
	"math"
	"testing"
	"time"
)

func (h *harness) submitN(d *Dispatcher, r Request, n int) []*entry {
	h.t.Helper()
	out := make([]*entry, n)
	for i := range out {
		out[i] = h.mustSubmit(d, r)
	}
	return out
}

func (h *harness) running(d *Dispatcher, es []*entry) []*entry {
	var out []*entry
	for _, e := range es {
		if h.state(d, e) == stateGranted {
			out = append(out, e)
		}
	}
	return out
}

// releaseAll releases every running entry of es.
func (h *harness) releaseAll(d *Dispatcher, es []*entry) {
	for _, e := range h.running(d, es) {
		e.release()
	}
}

// drain withdraws every queued entry of es.
func (h *harness) drain(d *Dispatcher, es []*entry) {
	for _, e := range es {
		if s := h.state(d, e); s == stateWaiting || s == stateOrphan {
			d.cancel(e)
		}
	}
}

// Test 1: a lone tenant uses everything in a single-tenant deployment; with
// a second tenant known it holds at most ⌈C/2⌉, and ⌈P/2⌉ per host.
func TestLoneTenant(t *testing.T) {
	// P = 8 on two hosts, C = 16.
	h := newHarness(t, Config{PerHost: 8, Total: 16})
	h.d.SetTenantCount(1)
	es := append(h.submitN(h.d, req("a", "x"), 12), h.submitN(h.d, req("a", "y"), 12)...)
	if got := h.held(h.d, "a", ""); got != 16 {
		t.Fatalf("alone, a holds %d, want all 16", got)
	}
	h.drain(h.d, es)
	h.releaseAll(h.d, es)
	checkIdle(t, h.d)

	h.d.SetTenantCount(2)
	es = append(h.submitN(h.d, req("a", "x"), 12), h.submitN(h.d, req("a", "y"), 12)...)
	if x, y, all := h.held(h.d, "a", "x"), h.held(h.d, "a", "y"), h.held(h.d, "a", ""); x != 4 || y != 4 || all != 8 {
		t.Fatalf("with a second tenant known, a holds %d on x, %d on y, %d in all; want 4, 4, 8", x, y, all)
	}
	checkInvariants(t, h.d)
	h.drain(h.d, es)
	h.releaseAll(h.d, es)
	checkIdle(t, h.d)
}

// Test 2: two tenants on one host settle to within one slot of the
// objective, the second arriving while the first holds its ceiling.
func TestTwoTenants(t *testing.T) {
	// P = 16 (14 for holders, ceiling 8), C = 0; holds of about 10 s.
	spec := simSpec{
		cfg:         Config{PerHost: 16, QueueWait: 5 * time.Second},
		tenantCount: 2,
		flows: []flowSpec{
			{tenant: "a", host: "x", clients: 30, hold: 10 * time.Second},
			{tenant: "b", host: "x", clients: 30, hold: 10 * time.Second, after: time.Minute},
		},
		warm: 3 * time.Minute, measure: 10 * time.Minute, seed: 2,
	}
	res, _ := runSim(t, spec)
	for _, tn := range []string{"a", "b"} {
		if got := res.tenantShare(spec, tn, ""); math.Abs(got-7) > 1 {
			t.Errorf("%s holds %.2f on average, want 7 ± 1", tn, got)
		}
	}
}

// Test 3: a tenant's mirrors take turns, on one host and on each of two.
func TestMirrorsAlternate(t *testing.T) {
	// P = 8 per host, C = 0, one tenant.
	h := newHarness(t, Config{PerHost: 8})
	h.d.SetTenantCount(1)
	for _, host := range []string{"x", "y"} {
		fill := h.submitN(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m0", Host: host}, 8)
		h.submitN(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m1", Host: host}, 6)
		h.submitN(h.d, Request{Tenant: "a", Principal: "p", Mirror: "m2", Host: host}, 6)
		var order []string
		h.d.onStart = func(e *entry) { order = append(order, e.mirror) }
		for _, e := range fill {
			e.release()
		}
		h.d.onStart = nil
		want := []string{"m1", "m2", "m1", "m2", "m1", "m2", "m1", "m2"}
		if len(order) != len(want) {
			t.Fatalf("on %s started %v, want %v", host, order, want)
		}
		for i := range want {
			if order[i] != want[i] {
				t.Fatalf("on %s started %v, want %v", host, order, want)
			}
		}
	}
	checkInvariants(t, h.d)
}

// Test 4: a tenant heavy on one host gets less of another while the total
// binds, and an equal share of it while it doesn't.
func TestHeavyElsewhere(t *testing.T) {
	t.Run("total binds", func(t *testing.T) {
		// C = 24 (21 for holders, ceiling 12); x P = 16; y P = 24 (21 for
		// holders, ceiling 12).
		h := newHarness(t, Config{PerHost: 16, Total: 24, Limits: map[string]HostLimit{"y": {MaxInflight: 24}}})
		h.d.SetTenantCount(2)
		h.submitN(h.d, req("a", "x"), 6)
		h.batch(h.d, func() {
			h.submitN(h.d, req("a", "y"), 20)
			h.submitN(h.d, req("b", "y"), 20)
		})
		ay, b := h.held(h.d, "a", "y"), h.held(h.d, "b", "y")
		if h.inUse(h.d, "") != 21 {
			t.Fatalf("%d in use, want the 21 holders' slots", h.inUse(h.d, ""))
		}
		// Max-min of totals: a 6 + ay, b; ay + b = 15.
		if b < 10 || b > 11 || ay+6 < b-1 || ay+6 > b+1 {
			t.Errorf("a holds %d on y (%d in all), b %d; want totals within one of 10.5", ay, ay+6, b)
		}
		checkInvariants(t, h.d)
	})
	t.Run("total doesn't bind", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 16, Limits: map[string]HostLimit{"y": {MaxInflight: 24}}})
		h.d.SetTenantCount(2)
		h.submitN(h.d, req("a", "x"), 6)
		h.batch(h.d, func() {
			h.submitN(h.d, req("a", "y"), 20)
			h.submitN(h.d, req("b", "y"), 20)
		})
		ay, b := h.held(h.d, "a", "y"), h.held(h.d, "b", "y")
		if ay+b != 21 || ay < 10 || b < 10 {
			t.Errorf("a holds %d on y, b %d; want an equal split of y's 21", ay, b)
		}
	})
}

// Test 5: holds ten times longer don't buy more slot-seconds.
func TestHoldRatio(t *testing.T) {
	// P = 4 (3 for holders, ceiling 2), C = 0.
	spec := simSpec{
		cfg:         Config{PerHost: 4, QueueWait: 5 * time.Second},
		tenantCount: 2,
		flows: []flowSpec{
			{tenant: "long", host: "x", clients: 10, hold: 10 * time.Second, fixed: true},
			{tenant: "short", host: "x", clients: 10, hold: time.Second, fixed: true},
		},
		warm: 5 * time.Minute, measure: time.Hour, seed: 5, stagger: 10 * time.Second,
	}
	res, _ := runSim(t, spec)
	long, short := res.tenantShare(spec, "long", ""), res.tenantShare(spec, "short", "")
	if math.Abs(long-short)/(long+short) > 0.05 {
		t.Errorf("slot-seconds per second: long %.3f, short %.3f; want equal within 0.05", long, short)
	}
}

// Test 6: a tenant busy on one host is light on another, and starts there
// at once inside that host's reserve.
func TestLightTenantCrossingHosts(t *testing.T) {
	// C = 64 (56 for holders); x P = 8; y P = 16 (14 for holders, ceiling 8).
	h := newHarness(t, Config{PerHost: 8, Total: 64, Limits: map[string]HostLimit{"y": {MaxInflight: 16}}})
	h.d.SetTenantCount(3)
	h.submitN(h.d, req("l", "x"), 2)
	h.submitN(h.d, req("h1", "y"), 10)
	h.submitN(h.d, req("h2", "y"), 10)
	if got := h.inUse(h.d, "y"); got != 14 {
		t.Fatalf("y has %d in use, want its 14 holders' slots", got)
	}
	first := h.mustSubmit(h.d, req("l", "y"))
	second := h.mustSubmit(h.d, req("l", "y"))
	if h.state(h.d, first) != stateGranted {
		t.Error("a tenant light on y but busy on x did not start inside y's reserve")
	}
	if h.state(h.d, second) != stateWaiting {
		t.Error("its second request started though it no longer is light on y")
	}
	checkInvariants(t, h.d)
}

// Test 7: the two-constraint objective, as the reference allocation has it.
func TestTwoConstraintObjective(t *testing.T) {
	cases := []struct {
		name string
		tp   topology
	}{
		// Each tenant gets 14/3 of the total: a splits itself over both
		// hosts.
		{"a on both hosts", topology{c: 16, p: map[string]int{"x": 16, "y": 16}, reserves: true, demand: map[string]map[string]int{
			"a": {"x": 30, "y": 30}, "b": {"y": 30}, "d": {"x": 30},
		}}},
		// b's only host is small, so a takes the rest up to its ceiling.
		{"a small host caps b", topology{c: 16, p: map[string]int{"x": 16, "y": 4}, reserves: true, demand: map[string]map[string]int{
			"a": {"x": 30}, "b": {"y": 30},
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkAgainstReference(t, tc.tp, 7, 10*time.Second)
		})
	}
}

// checkAgainstReference runs saturating clients on tp's flows and compares
// each tenant's mean holding with the reference allocation, within 0.05 of
// capacity.
func checkAgainstReference(t *testing.T, tp topology, seed uint64, hold time.Duration) {
	t.Helper()
	cfg := Config{Total: tp.c, QueueWait: 5 * time.Second, Limits: map[string]HostLimit{}}
	for h, p := range tp.p {
		cfg.Limits[h] = HostLimit{MaxInflight: p}
	}
	cfg.PerHost = 1 // every host the topology names has its own cap
	spec := simSpec{cfg: cfg, warm: 5 * time.Minute, measure: 15 * time.Minute, seed: seed, stagger: 20 * time.Second}
	spec.tenantCount = 1
	if tp.reserves {
		spec.tenantCount = 2
	}
	for tn, byHost := range tp.demand {
		for h, n := range byHost {
			spec.flows = append(spec.flows, flowSpec{tenant: tn, host: h, clients: n, hold: hold})
		}
	}
	res, _ := runSim(t, spec)
	perHost, perTenant := tp.reference()
	if perTenant != nil {
		tol := 0.05 * float64(tp.c)
		for tn, want := range perTenant {
			if got := res.tenantShare(spec, tn, ""); math.Abs(got-want) > tol {
				t.Errorf("tenant %s holds %.2f in all, reference %.2f (± %.2f)", tn, got, want, tol)
			}
		}
		return
	}
	for tn, byHost := range perHost {
		for h, want := range byHost {
			tol := 0.05 * float64(tp.p[h])
			if got := res.tenantShare(spec, tn, h); math.Abs(got-want) > tol {
				t.Errorf("tenant %s holds %.2f on %s, reference %.2f (± %.2f)", tn, got, h, want, tol)
			}
		}
	}
}

// Test 8: after a lone tenant has held its ceiling, a second converges to
// its share within twice the hold.
func TestConvergenceAfterLoneTenant(t *testing.T) {
	// P = 16 (14 for holders, ceiling 8); holds of 10 s.
	var bAt20 int
	spec := simSpec{
		cfg:         Config{PerHost: 16, QueueWait: 5 * time.Second},
		tenantCount: 2,
		flows: []flowSpec{
			{tenant: "a", host: "x", clients: 30, hold: 10 * time.Second, fixed: true},
			{tenant: "b", host: "x", clients: 30, hold: 10 * time.Second, fixed: true, after: 2 * time.Minute},
		},
		warm: 0, measure: 4 * time.Minute, seed: 8,
		probes: []probe{{at: 2*time.Minute + 20*time.Second, fn: func(h *harness) { bAt20 = h.held(h.d, "b", "x") }}},
	}
	runSim(t, spec)
	if bAt20 < 6 {
		t.Errorf("b holds %d two holds after arriving, want at least 6 of its 7", bAt20)
	}
}

// Test 9: reserves serve light tenants at once, per host and per replica.
func TestReserves(t *testing.T) {
	t.Run("host", func(t *testing.T) {
		// P = 16 (reserve 2, ceiling 8), C = 0.
		h := newHarness(t, Config{PerHost: 16})
		h.d.SetTenantCount(2)
		h.submitN(h.d, req("a", "x"), 10)
		h.submitN(h.d, req("b", "x"), 10)
		if got := h.inUse(h.d, "x"); got != 14 {
			t.Fatalf("heavy tenants hold %d, want the 14 holders' slots", got)
		}
		c, d, e := h.mustSubmit(h.d, req("c", "x")), h.mustSubmit(h.d, req("d", "x")), h.mustSubmit(h.d, req("e", "x"))
		if h.state(h.d, c) != stateGranted || h.state(h.d, d) != stateGranted {
			t.Error("light tenants did not start in the host's reserve")
		}
		if h.state(h.d, e) != stateWaiting {
			t.Error("a light tenant started past the host's cap")
		}
	})
	t.Run("replica", func(t *testing.T) {
		// C = 32 (reserve 4, 28 for holders, ceiling 16); x and y P = 16.
		h := newHarness(t, Config{PerHost: 16, Total: 32})
		h.d.SetTenantCount(2)
		h.batch(h.d, func() {
			for _, tn := range []string{"a", "b", "c", "d"} {
				h.submitN(h.d, req(tn, "x"), 6)
				h.submitN(h.d, req(tn, "y"), 6)
			}
		})
		if got := h.inUse(h.d, ""); got != 28 {
			t.Fatalf("heavy tenants hold %d, want the 28 holders' slots", got)
		}
		heavy := h.mustSubmit(h.d, req("a", "x"))
		e, f := h.mustSubmit(h.d, req("e", "x")), h.mustSubmit(h.d, req("f", "y"))
		if h.state(h.d, e) != stateGranted || h.state(h.d, f) != stateGranted {
			t.Error("light tenants did not start in the replica's reserve")
		}
		if h.state(h.d, heavy) != stateWaiting {
			t.Error("a heavy tenant started inside the replica's reserve")
		}
		checkInvariants(t, h.d)
	})
}

// Test 10: reserves and ceilings switch on with a second tenant and off
// with one; running fetches are never cut.
func TestReserveAndCeilingSwitch(t *testing.T) {
	// P = 16 (reserve 2, ceiling 8).
	t.Run("by count", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 16})
		h.d.SetTenantCount(1)
		run := h.submitN(h.d, req("a", "x"), 16)
		more := h.submitN(h.d, req("a", "x"), 10)
		h.d.SetTenantCount(2)
		if got := h.held(h.d, "a", "x"); got != 16 {
			t.Fatalf("a holds %d after the switch, want its 16 kept", got)
		}
		for i := range 9 {
			run[i].release()
		}
		if got := h.held(h.d, "a", "x"); got != 8 {
			t.Errorf("a holds %d after nine releases, want its ceiling of 8", got)
		}
		h.d.SetTenantCount(1)
		if got := h.held(h.d, "a", "x"); got != 16 {
			t.Errorf("a holds %d with one tenant again, want 16", got)
		}
		_ = more
		checkInvariants(t, h.d)
	})
	t.Run("by a second tenant id", func(t *testing.T) {
		h := newHarness(t, Config{PerHost: 16})
		run := h.submitN(h.d, req("a", "x"), 16)
		h.submitN(h.d, req("a", "x"), 4)
		b := h.mustSubmit(h.d, req("b", "x"))
		run[0].release()
		if h.state(h.d, b) != stateGranted {
			t.Error("the second tenant, light, did not take the freed slot")
		}
		run[1].release()
		if got := h.held(h.d, "a", "x"); got != 14 {
			t.Errorf("a holds %d, want 14: past its ceiling it starts nothing", got)
		}
		checkInvariants(t, h.d)
	})
}

// Test 18: an incumbent holding long fetches is held to its ceiling, so
// established tenants arriving later start without waiting out its holds.
func TestCeilingBoundsIncumbent(t *testing.T) {
	// P = 16 (14 for holders, ceiling 8), C = 0; the incumbent holds 10
	// minutes.
	var bFirst, cFirst time.Duration
	spec := simSpec{
		cfg:         Config{PerHost: 16, QueueWait: 5 * time.Second},
		tenantCount: 2,
		flows: []flowSpec{
			{tenant: "inc", host: "x", clients: 40, hold: 10 * time.Minute, fixed: true},
			// b and c fetched a little earlier, so neither is light.
			{tenant: "b", host: "x", clients: 1, hold: 20 * time.Second, fixed: true, after: 30 * time.Second},
			{tenant: "c", host: "x", clients: 1, hold: 20 * time.Second, fixed: true, after: 30 * time.Second},
		},
		warm: 0, measure: 3 * time.Minute, seed: 18,
	}
	res, _ := runSim(t, spec)
	bFirst, cFirst = res.flows[1].firstStart, res.flows[2].firstStart
	for name, at := range map[string]time.Duration{"b": bFirst, "c": cFirst} {
		if at < 0 || at > 30*time.Second+time.Second {
			t.Errorf("%s first started at %s, want at once on arriving at 30s", name, at)
		}
	}
	if got := res.tenantShare(spec, "inc", ""); got > 8.001 {
		t.Errorf("the incumbent held %.2f on average, above its ceiling of 8", got)
	}
}

// Test 19: a developer's request in a tenant whose CI token has hundreds
// queued starts at the tenant's next completion, and the tenant's share is
// unchanged.
func TestPrincipals(t *testing.T) {
	// P = 256 (224 for holders, ceiling 128), C = 0.
	h := newHarness(t, Config{PerHost: 256})
	h.d.SetTenantCount(2)
	var ci []*entry
	h.batch(h.d, func() {
		ci = h.submitN(h.d, Request{Tenant: "t", Principal: "ci", Mirror: "m", Host: "x"}, 500)
		h.submitN(h.d, Request{Tenant: "u", Principal: "u", Mirror: "m", Host: "x"}, 300)
	})
	dev := h.mustSubmit(h.d, Request{Tenant: "t", Principal: "dev", Mirror: "m", Host: "x"})
	if got, u := h.held(h.d, "t", "x"), h.held(h.d, "u", "x"); got != 112 || u != 112 {
		t.Fatalf("t holds %d and u %d, want the 224 holders' slots split", got, u)
	}
	h.running(h.d, ci)[0].release()
	if h.state(h.d, dev) != stateGranted {
		t.Fatal("the developer's request did not start at t's next completion")
	}
	if got, u := h.held(h.d, "t", "x"), h.held(h.d, "u", "x"); got != 112 || u != 112 {
		t.Errorf("t holds %d and u %d, want 112 each as before", got, u)
	}
	checkInvariants(t, h.d)
}

// A tenant with one principal gets what a tenant with several does: the
// principal level only orders a tenant's own requests.
func TestLonePrincipalLosesNothing(t *testing.T) {
	// P = 16 (14 for holders, ceiling 8), C = 0.
	h := newHarness(t, Config{PerHost: 16})
	h.d.SetTenantCount(2)
	h.batch(h.d, func() {
		for range 10 {
			h.mustSubmit(h.d, Request{Tenant: "solo", Principal: "p", Mirror: "m", Host: "x"})
			h.mustSubmit(h.d, Request{Tenant: "many", Principal: "p1", Mirror: "m", Host: "x"})
			h.mustSubmit(h.d, Request{Tenant: "many", Principal: "p2", Mirror: "m", Host: "x"})
		}
	})
	if s, m := h.held(h.d, "solo", "x"), h.held(h.d, "many", "x"); s != 7 || m != 7 {
		t.Errorf("solo holds %d and many %d, want 7 each", s, m)
	}
}
