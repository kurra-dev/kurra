package fairqueue

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"
)

// flowSpec is a group of identical clients: each makes one request after
// another, holding its slot for about hold, and, when refused, retrying
// after the Retry-After it was given until it has made attempts tries (0:
// no limit), then moving on to its next request.
type flowSpec struct {
	tenant, principal, mirror, host string
	clients                         int
	hold                            time.Duration
	attempts                        int
	// fixed holds for exactly hold; otherwise holds vary by ±50%.
	fixed bool
	// after delays the flow's first request.
	after time.Duration
}

type simSpec struct {
	cfg           Config
	tenantCount   int
	flows         []flowSpec
	warm, measure time.Duration
	seed          uint64
	stagger       time.Duration
	// probes run at their time from the start, on the clock.
	probes []probe
}

type probe struct {
	at time.Duration
	fn func(*harness)
}

type flowStats struct {
	slotSeconds float64 // inside the measured window
	starts      int     // inside the window
	refusals    int     // inside the window
	giveUps     int     // inside the window
	firstStart  time.Duration
	latencies   []time.Duration // from a request's first try to its start, inside the window
}

type simResult struct {
	flows  []flowStats
	window time.Duration
}

// tenantShare is tenant's mean holding over the window, on host or, for
// host "", across hosts.
func (r simResult) tenantShare(spec simSpec, tenant, host string) float64 {
	s := 0.0
	for i, f := range spec.flows {
		if f.tenant == tenant && (host == "" || f.host == host) {
			s += r.flows[i].slotSeconds
		}
	}
	return s / r.window.Seconds()
}

func (r simResult) sum(spec simSpec, tenant string, pick func(flowStats) int) int {
	n := 0
	for i, f := range spec.flows {
		if f.tenant == tenant {
			n += pick(r.flows[i])
		}
	}
	return n
}

func (r simResult) latencies(spec simSpec, tenant string) []time.Duration {
	var all []time.Duration
	for i, f := range spec.flows {
		if f.tenant == tenant {
			all = append(all, r.flows[i].latencies...)
		}
	}
	slices.Sort(all)
	return all
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[min(len(sorted)-1, int(math.Ceil(p*float64(len(sorted))))-1)]
}

// runSim runs spec's clients on a fake clock until warm + measure, and
// measures every flow over the measure window.
func runSim(t testing.TB, spec simSpec) (simResult, *harness) {
	t.Helper()
	h := newHarness(t, spec.cfg)
	if spec.tenantCount > 0 {
		h.d.SetTenantCount(spec.tenantCount)
	}
	ws := start.Add(spec.warm)
	end := ws.Add(spec.measure)
	res := simResult{flows: make([]flowStats, len(spec.flows)), window: spec.measure}
	for i := range res.flows {
		res.flows[i].firstStart = -1
	}
	var mu sync.Mutex
	held := make([]int, len(spec.flows))
	last := make([]time.Time, len(spec.flows))
	for i := range last {
		last[i] = start
	}
	account := func(i int, now time.Time, delta int) {
		a, b := maxTime(last[i], ws), minTime(now, end)
		if b.After(a) {
			res.flows[i].slotSeconds += float64(held[i]) * b.Sub(a).Seconds()
		}
		held[i] += delta
		last[i] = now
	}
	inWindow := func(now time.Time) bool { return !now.Before(ws) && now.Before(end) }

	for fi, f := range spec.flows {
		for ci := range f.clients {
			rng := rand.New(rand.NewPCG(spec.seed, uint64(fi)<<20|uint64(ci)))
			delay := f.after
			if spec.stagger > 0 {
				delay += time.Duration(rng.Int64N(int64(spec.stagger)))
			}
			r := Request{Tenant: f.tenant, Principal: f.principal, Mirror: f.mirror, Host: f.host}
			if r.Principal == "" {
				r.Principal = f.tenant
			}
			if r.Mirror == "" {
				r.Mirror = "m"
			}
			h.clk.Go(func() {
				if delay > 0 {
					h.clk.Sleep(delay)
				}
				for h.clk.Now().Before(end) {
					first := h.clk.Now()
					for tries := 1; ; tries++ {
						release, err := h.d.Acquire(context.Background(), r)
						now := h.clk.Now()
						if err == nil {
							mu.Lock()
							account(fi, now, 1)
							if inWindow(now) {
								fs := &res.flows[fi]
								fs.starts++
								fs.latencies = append(fs.latencies, now.Sub(first))
							}
							if res.flows[fi].firstStart < 0 {
								res.flows[fi].firstStart = now.Sub(start)
							}
							mu.Unlock()
							hold := f.hold
							if !f.fixed {
								hold = time.Duration(float64(f.hold) * (0.5 + rng.Float64()))
							}
							h.clk.Sleep(hold)
							mu.Lock()
							account(fi, h.clk.Now(), -1)
							mu.Unlock()
							release()
							break
						}
						var b *Busy
						if !errors.As(err, &b) {
							t.Errorf("client of %s: %v", f.tenant, err)
							return
						}
						mu.Lock()
						if inWindow(now) {
							res.flows[fi].refusals++
						}
						gaveUp := f.attempts > 0 && tries >= f.attempts
						if gaveUp && inWindow(now) {
							res.flows[fi].giveUps++
						}
						mu.Unlock()
						if gaveUp || !now.Before(end) {
							break
						}
						h.clk.Sleep(max(b.RetryAfter, time.Second))
					}
				}
			})
		}
	}
	for _, p := range spec.probes {
		h.clk.AfterFunc(p.at, func() { p.fn(h) })
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.clk.Run()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Minute):
		t.Fatal("the simulation never finished")
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range spec.flows {
		account(i, end, 0)
	}
	checkInvariants(t, h.d)
	checkIdle(t, h.d)
	return res, h
}

// The reference allocations, in the fluid limit: what each tenant holds
// once shares have converged, from the caps alone.

// waterFill shares capacity among demands, max-min fair.
func waterFill(capacity float64, demands map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(demands))
	keys := make([]string, 0, len(demands))
	for k := range demands {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return demands[keys[i]] < demands[keys[j]] })
	left := capacity
	for i, k := range keys {
		share := left / float64(len(keys)-i)
		out[k] = min(demands[k], share)
		left -= out[k]
	}
	return out
}

// network is the fluid allocation problem across hosts: each tenant takes
// at most tenantCap in total and pairCap[t][h] on each host; each host
// serves at most hostCap; all hosts together at most totalCap.
type network struct {
	tenants   []string
	hosts     []string
	tenantCap map[string]float64
	pairCap   map[string]map[string]float64
	hostCap   map[string]float64
	totalCap  float64
}

// feasible reports whether every tenant can hold x[tenant] at once.
func (n network) feasible(x map[string]float64) bool {
	want := 0.0
	for _, t := range n.tenants {
		if x[t] > n.tenantCap[t]+1e-9 {
			return false
		}
		want += x[t]
	}
	nt, nh := len(n.tenants), len(n.hosts)
	src, agg, sink := 0, nt+nh+1, nt+nh+2
	g := newFlowGraph(nt + nh + 3)
	for i, t := range n.tenants {
		g.add(src, 1+i, x[t])
		for j, h := range n.hosts {
			if c := n.pairCap[t][h]; c > 0 {
				g.add(1+i, 1+nt+j, c)
			}
		}
	}
	for j, h := range n.hosts {
		g.add(1+nt+j, agg, n.hostCap[h])
	}
	g.add(agg, sink, n.totalCap)
	return g.maxFlow(src, sink) >= want-1e-7
}

// maxMin is the max-min fair tenant totals: every tenant rises together,
// and each stops where it can rise no further.
func (n network) maxMin() map[string]float64 {
	x := make(map[string]float64, len(n.tenants))
	frozen := make(map[string]bool, len(n.tenants))
	level := 0.0
	for len(frozen) < len(n.tenants) {
		lo, hi := level, n.totalCap
		for range 60 {
			mid := (lo + hi) / 2
			for _, t := range n.tenants {
				if !frozen[t] {
					x[t] = mid
				}
			}
			if n.feasible(x) {
				lo = mid
			} else {
				hi = mid
			}
		}
		level = lo
		for _, t := range n.tenants {
			if !frozen[t] {
				x[t] = level
			}
		}
		progressed := false
		for _, t := range n.tenants {
			if frozen[t] {
				continue
			}
			x[t] = level + 1e-4
			if !n.feasible(x) {
				frozen[t] = true
				progressed = true
			}
			x[t] = level
		}
		if !progressed {
			for _, t := range n.tenants {
				frozen[t] = true
			}
		}
	}
	return x
}

type flowEdge struct {
	to, rev int
	cap     float64
}

type flowGraph struct{ adj [][]flowEdge }

func newFlowGraph(n int) *flowGraph { return &flowGraph{adj: make([][]flowEdge, n)} }

func (g *flowGraph) add(from, to int, c float64) {
	g.adj[from] = append(g.adj[from], flowEdge{to: to, rev: len(g.adj[to]), cap: c})
	g.adj[to] = append(g.adj[to], flowEdge{to: from, rev: len(g.adj[from]) - 1})
}

// maxFlow is Edmonds-Karp.
func (g *flowGraph) maxFlow(s, t int) float64 {
	total := 0.0
	for {
		prev := make([][2]int, len(g.adj))
		for i := range prev {
			prev[i] = [2]int{-1, -1}
		}
		prev[s] = [2]int{s, -1}
		queue := []int{s}
		for len(queue) > 0 && prev[t][0] < 0 {
			u := queue[0]
			queue = queue[1:]
			for i, e := range g.adj[u] {
				if e.cap > 1e-12 && prev[e.to][0] < 0 {
					prev[e.to] = [2]int{u, i}
					queue = append(queue, e.to)
				}
			}
		}
		if prev[t][0] < 0 {
			return total
		}
		push := math.Inf(1)
		for v := t; v != s; v = prev[v][0] {
			push = min(push, g.adj[prev[v][0]][prev[v][1]].cap)
		}
		for v := t; v != s; v = prev[v][0] {
			e := &g.adj[prev[v][0]][prev[v][1]]
			e.cap -= push
			g.adj[v][e.rev].cap += push
		}
		total += push
	}
}

// topology is a set of flows on hosts, for the reference allocation.
type topology struct {
	c        int
	p        map[string]int
	reserves bool
	// demand is each (tenant, host)'s clients.
	demand map[string]map[string]int
	// used, when set for a (tenant, host), replaces its demand: what a flow
	// with fewer clients than its share actually held, since a client
	// asking again only after its release can't keep its slot.
	used map[string]map[string]float64
}

func (tp topology) demandOf(tn, h string) float64 {
	if u, ok := tp.used[tn][h]; ok {
		return u
	}
	return float64(tp.demand[tn][h])
}

func (tp topology) hostCaps() map[string]int {
	out := make(map[string]int, len(tp.p))
	for h, p := range tp.p {
		n := 0
		if tp.reserves && p >= 2 {
			n = max(1, p/8)
		}
		out[h] = p - n
	}
	return out
}

func (tp topology) totalHolders() int {
	if tp.reserves && tp.c >= 2 {
		return tp.c - max(1, tp.c/8)
	}
	return tp.c
}

// binding reports whether the replica total binds once every flow is
// served as far as its host allows.
func (tp topology) binding() bool {
	if tp.c == 0 {
		return false
	}
	caps := tp.hostCaps()
	sum := 0
	for h := range tp.p {
		d := 0
		for _, byHost := range tp.demand {
			d += byHost[h]
		}
		sum += min(d, caps[h])
	}
	return sum >= tp.totalHolders()
}

// pairCap is what tn may hold on h: its demand, under the host ceiling.
func (tp topology) pairCap(tn, h string) float64 {
	c := tp.demandOf(tn, h)
	if tp.reserves {
		c = min(c, float64((tp.p[h]+1)/2))
	}
	return c
}

// reference is the max-min fair allocation: per (tenant, host) when the
// total doesn't bind, and per tenant across hosts when it does.
func (tp topology) reference() (perHost map[string]map[string]float64, perTenant map[string]float64) {
	caps := tp.hostCaps()
	if !tp.binding() {
		perHost = map[string]map[string]float64{}
		for h := range tp.p {
			demands := map[string]float64{}
			for tn, byHost := range tp.demand {
				if byHost[h] > 0 {
					demands[tn] = tp.pairCap(tn, h)
				}
			}
			for tn, v := range waterFill(float64(caps[h]), demands) {
				if perHost[tn] == nil {
					perHost[tn] = map[string]float64{}
				}
				perHost[tn][h] = v
			}
		}
		return perHost, nil
	}
	n := network{tenantCap: map[string]float64{}, pairCap: map[string]map[string]float64{}, hostCap: map[string]float64{}, totalCap: float64(tp.totalHolders())}
	for h := range tp.p {
		n.hosts = append(n.hosts, h)
		n.hostCap[h] = float64(caps[h])
	}
	sort.Strings(n.hosts)
	for tn, byHost := range tp.demand {
		n.tenants = append(n.tenants, tn)
		n.pairCap[tn] = map[string]float64{}
		total := 0.0
		for h := range byHost {
			n.pairCap[tn][h] = tp.pairCap(tn, h)
			total += n.pairCap[tn][h]
		}
		if tp.reserves {
			total = min(total, float64((tp.c+1)/2))
		}
		n.tenantCap[tn] = total
	}
	sort.Strings(n.tenants)
	// A host takes more than half the total only while no other host could
	// take more: cap each at half, then lift the cap of a host at it while
	// every other host is full or has served all its demand.
	share := float64((tp.c + 1) / 2)
	shared := map[string]bool{}
	if len(n.hosts) > 1 {
		for _, h := range n.hosts {
			shared[h] = true
		}
	}
	for {
		capped := network{tenants: n.tenants, hosts: n.hosts, tenantCap: n.tenantCap, pairCap: n.pairCap, hostCap: map[string]float64{}, totalCap: n.totalCap}
		for _, h := range n.hosts {
			capped.hostCap[h] = n.hostCap[h]
			if shared[h] {
				capped.hostCap[h] = min(n.hostCap[h], share)
			}
		}
		totals := capped.maxMin()
		onHost := capped.assign(totals)
		lifted := false
		for _, h := range n.hosts {
			if !shared[h] || onHost[h] < share-1e-6 {
				continue
			}
			othersDone := true
			for _, g := range n.hosts {
				demand := 0.0
				for _, tn := range n.tenants {
					demand += n.pairCap[tn][g]
				}
				if g != h && onHost[g] < min(capped.hostCap[g], demand)-1e-6 {
					othersDone = false
				}
			}
			if othersDone {
				shared[h] = false
				lifted = true
			}
		}
		if !lifted {
			return nil, totals
		}
	}
}

// assign is how much of x each host carries in one feasible assignment.
func (n network) assign(x map[string]float64) map[string]float64 {
	nt, nh := len(n.tenants), len(n.hosts)
	src, agg, sink := 0, nt+nh+1, nt+nh+2
	g := newFlowGraph(nt + nh + 3)
	for i, t := range n.tenants {
		g.add(src, 1+i, x[t])
		for j, h := range n.hosts {
			if c := n.pairCap[t][h]; c > 0 {
				g.add(1+i, 1+nt+j, c)
			}
		}
	}
	hostEdge := make([]int, nh)
	for j, h := range n.hosts {
		hostEdge[j] = len(g.adj[1+nt+j])
		g.add(1+nt+j, agg, n.hostCap[h])
	}
	g.add(agg, sink, n.totalCap)
	g.maxFlow(src, sink)
	out := map[string]float64{}
	for j, h := range n.hosts {
		e := g.adj[1+nt+j][hostEdge[j]]
		out[h] = n.hostCap[h] - e.cap
	}
	return out
}

func TestReference_HandComputed(t *testing.T) {
	// Not binding: one host, P = 16 (holders 14, ceiling 8); a wants 3.
	tp := topology{p: map[string]int{"x": 16}, reserves: true, demand: map[string]map[string]int{
		"a": {"x": 3}, "b": {"x": 40}, "c": {"x": 40},
	}}
	ph, _ := tp.reference()
	if !near(ph["a"]["x"], 3) || !near(ph["b"]["x"], 5.5) || !near(ph["c"]["x"], 5.5) {
		t.Errorf("per host %v, want a 3, b and c 5.5", ph)
	}
	// Binding: C = 16 (holders 14, ceiling 8), two hosts of P = 16; a on
	// both, b only on y, d only on x. Totals 14/3 each.
	tp = topology{c: 16, p: map[string]int{"x": 16, "y": 16}, reserves: true, demand: map[string]map[string]int{
		"a": {"x": 40, "y": 40}, "b": {"y": 40}, "d": {"x": 40},
	}}
	_, pt := tp.reference()
	for _, tn := range []string{"a", "b", "d"} {
		if !near(pt[tn], 14.0/3) {
			t.Errorf("total of %s = %.3f, want %.3f", tn, pt[tn], 14.0/3)
		}
	}
	// Binding with a small host: b can have no more than y's 3 holders.
	tp = topology{c: 16, p: map[string]int{"x": 16, "y": 4}, reserves: true, demand: map[string]map[string]int{
		"a": {"x": 40}, "b": {"y": 40},
	}}
	_, pt = tp.reference()
	if !near(pt["b"], 2) || !near(pt["a"], 8) {
		t.Errorf("totals %v, want b 2 (y's ceiling), a 8 (its ceiling)", pt)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-3 }
