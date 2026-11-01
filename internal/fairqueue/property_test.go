package fairqueue

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// Test 16: a hundred tenants on one host, half fetching for a minute at a
// time with docker's five tries, half for a second with npm's two, each
// client waiting the real queue wait and obeying Retry-After.
func TestManyTenantsMixedHolds(t *testing.T) {
	// P = 64 (56 for holders): a fair share of 0.56 each.
	const fair = 56.0 / 100
	spec := simSpec{
		cfg:         Config{PerHost: 64, QueueWait: 5 * time.Second},
		tenantCount: 100,
		warm:        5 * time.Minute, measure: 20 * time.Minute, seed: 16, stagger: 30 * time.Second,
	}
	for i := range 50 {
		spec.flows = append(spec.flows,
			flowSpec{tenant: fmt.Sprintf("long%02d", i), host: "x", clients: 2, hold: time.Minute, attempts: 5},
			flowSpec{tenant: fmt.Sprintf("short%02d", i), host: "x", clients: 4, hold: time.Second, attempts: 2})
	}
	res, _ := runSim(t, spec)

	var shortLat []time.Duration
	for i := range 50 {
		short, long := fmt.Sprintf("short%02d", i), fmt.Sprintf("long%02d", i)
		if got := res.tenantShare(spec, short, ""); got < 0.75*fair {
			t.Errorf("%s held %.3f, want at least 0.75 of its fair %.2f", short, got, fair)
		}
		shortLat = append(shortLat, res.latencies(spec, short)...)
		if got := res.tenantShare(spec, long, ""); got < 0.75*fair || got > 1.35*fair {
			t.Errorf("%s held %.3f, want within [0.75, 1.35] of its fair %.2f", long, got, fair)
		}
		starts := res.sum(spec, long, func(f flowStats) int { return f.starts })
		giveUps := res.sum(spec, long, func(f flowStats) int { return f.giveUps })
		if starts < 4 {
			t.Errorf("%s completed %d fetches in 20 minutes, want at least 4", long, starts)
		}
		if done := float64(starts) / float64(starts+giveUps); done < 0.2 {
			t.Errorf("%s: %.2f of its requests started before the client gave up, want at least 0.2", long, done)
		}
	}
	slices.Sort(shortLat)
	if p99 := percentile(shortLat, 0.99); p99 > 3*spec.cfg.QueueWait {
		t.Errorf("short tenants' p99 start %s, want within three queue waits", p99)
	}
}

// Test 17: on random topologies, with the same retrying clients, every
// tenant's mean holding is within 0.05 of capacity of progressive filling
// under the effective caps.
func TestObjectiveProperty(t *testing.T) {
	for seed := range uint64(48) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 17))
			tp, holds, attempts := randomTopology(rng)
			res, spec := simTopology(t, tp, holds, attempts, seed)
			checkShares(t, tp, res, spec)
		})
	}
}

// randomTopology draws hosts, a replica total and tenants on random hosts,
// each flow either saturating or wanting a few slots, until the total
// clearly binds or clearly doesn't, and the replica ceiling stays out of a
// regime that doesn't bind.
func randomTopology(rng *rand.Rand) (topology, map[[2]string]time.Duration, map[[2]string]int) {
	pick := func(xs []int) int { return xs[rng.IntN(len(xs))] }
	for {
		tp := topology{p: map[string]int{}, reserves: true, demand: map[string]map[string]int{}}
		hosts := []string{"x", "y", "z"}[:1+rng.IntN(3)]
		for _, h := range hosts {
			tp.p[h] = pick([]int{8, 16, 24, 32})
		}
		if rng.IntN(2) == 0 {
			tp.c = pick([]int{16, 24, 32, 48})
		}
		holds := map[[2]string]time.Duration{}
		attempts := map[[2]string]int{}
		for i := range 2 + rng.IntN(4) {
			tn := fmt.Sprintf("t%d", i)
			tp.demand[tn] = map[string]int{}
			for _, h := range hosts {
				if rng.IntN(3) == 0 && len(tp.demand[tn]) > 0 {
					continue
				}
				n := tp.p[h]
				if rng.IntN(5) < 2 {
					n = 1 + rng.IntN(3)
				}
				tp.demand[tn][h] = n
				holds[[2]string{tn, h}] = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second}[rng.IntN(4)]
				attempts[[2]string{tn, h}] = pick([]int{0, 2, 5})
			}
		}
		if crisp(tp) {
			return tp, holds, attempts
		}
	}
}

func crisp(tp topology) bool {
	if tp.c == 0 {
		return true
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
	if diff := sum - tp.totalHolders(); diff > -3 && diff < 3 {
		return false
	}
	if tp.binding() {
		return true
	}
	perHost, _ := tp.reference()
	for _, byHost := range perHost {
		total := 0.0
		for _, v := range byHost {
			total += v
		}
		if total > float64((tp.c+1)/2)-1 {
			return false
		}
	}
	return true
}

// simTopology runs tp's flows with the given holds and tries (defaults: 10 s,
// no limit).
func simTopology(t *testing.T, tp topology, holds map[[2]string]time.Duration, attempts map[[2]string]int, seed uint64) (simResult, simSpec) {
	t.Helper()
	cfg := Config{Total: tp.c, QueueWait: 5 * time.Second, Limits: map[string]HostLimit{}}
	for h, p := range tp.p {
		cfg.Limits[h] = HostLimit{MaxInflight: p}
	}
	spec := simSpec{cfg: cfg, warm: 5 * time.Minute, measure: 15 * time.Minute, seed: seed, stagger: 20 * time.Second, tenantCount: 1}
	if tp.reserves {
		spec.tenantCount = 2
	}
	tenants := make([]string, 0, len(tp.demand))
	for tn := range tp.demand {
		tenants = append(tenants, tn)
	}
	slices.Sort(tenants)
	for _, tn := range tenants {
		hosts := make([]string, 0, len(tp.demand[tn]))
		for h := range tp.demand[tn] {
			hosts = append(hosts, h)
		}
		slices.Sort(hosts)
		for _, h := range hosts {
			hold, ok := holds[[2]string{tn, h}]
			if !ok {
				hold = 10 * time.Second
			}
			spec.flows = append(spec.flows, flowSpec{tenant: tn, host: h, clients: tp.demand[tn][h], hold: hold, attempts: attempts[[2]string{tn, h}]})
		}
	}
	res, _ := runSim(t, spec)
	return res, spec
}

// checkShares compares each tenant's mean holding with the reference, within
// 0.05 of capacity: of the total while it binds, of the host while it
// doesn't. Flows with fewer clients than their share enter the reference at
// what they held, and must have held most of what they asked for.
func checkShares(t *testing.T, tp topology, res simResult, spec simSpec) {
	t.Helper()
	perHost, perTenant := tp.reference()
	limited := func(tn, h string) bool {
		if perTenant != nil {
			total := 0.0
			for g := range tp.demand[tn] {
				total += tp.pairCap(tn, g)
			}
			return perTenant[tn] >= total-1e-6
		}
		return perHost[tn][h] >= tp.pairCap(tn, h)-1e-6
	}
	tp.used = map[string]map[string]float64{}
	for tn, byHost := range tp.demand {
		for h, n := range byHost {
			if !limited(tn, h) {
				continue
			}
			got := res.tenantShare(spec, tn, h)
			if tp.used[tn] == nil {
				tp.used[tn] = map[string]float64{}
			}
			tp.used[tn][h] = got
			if want := tp.pairCap(tn, h); got < 0.6*want {
				t.Errorf("C %d, P %v: tenant %s held %.2f on %s, under its share with %d clients, want at least 0.6 of %.2f", tp.c, tp.p, tn, got, h, n, want)
			}
		}
	}
	perHost, perTenant = tp.reference()
	if perTenant != nil {
		tol := 0.05 * float64(tp.c)
		for tn, want := range perTenant {
			if got := res.tenantShare(spec, tn, ""); math.Abs(got-want) > tol {
				t.Errorf("C %d, P %v: tenant %s holds %.2f in all, reference %.2f (± %.2f); demand %v", tp.c, tp.p, tn, got, want, tol, tp.demand)
			}
		}
		return
	}
	for tn, byHost := range perHost {
		for h, want := range byHost {
			tol := 0.05 * float64(tp.p[h])
			if got := res.tenantShare(spec, tn, h); math.Abs(got-want) > tol {
				t.Errorf("C %d, P %v: tenant %s holds %.2f on %s, reference %.2f (± %.2f); demand %v", tp.c, tp.p, tn, got, h, want, tol, tp.demand)
			}
		}
	}
}
