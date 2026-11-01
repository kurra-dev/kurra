package fairqueue

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// refModel is the dispatch rule done by brute force: every pick recomputes
// every key from the holdings and recent service, over every waiting
// request, with no heaps and no incremental counts. It keeps the same exact
// (held, u) service keys, rebased the same way.
type refModel struct {
	c          int
	p          map[string]int
	reservesOn bool
	epoch, now time.Time
	g          float64

	tHeld   map[string]int
	tU      map[string]float64
	tRec    map[string]bool
	thHeld  map[[2]string]int
	thU     map[[2]string]float64
	thRec   map[[2]string]bool
	pHeld   map[[3]string]int // tenant, principal, host
	mHeld   map[[3]string]int // tenant, mirror, host
	served  map[[4]string]uint64
	served0 uint64
	seq     uint64

	entries []*mEntry
	starts  []uint64

	orphanings, orphanStarts int
}

type mState uint8

const (
	mWaiting mState = iota
	mOrphan
	mRunning
	mGone
)

type mEntry struct {
	seq                             uint64
	tenant, principal, mirror, host string
	waiters                         *atomic.Int32
	state                           mState
	real                            *entry
}

func (e *mEntry) th() [2]string        { return [2]string{e.tenant, e.host} }
func (e *mEntry) fifo() [4]string      { return [4]string{e.tenant, e.principal, e.mirror, e.host} }
func (e *mEntry) orphaned() bool       { return e.waiters.Load() <= 0 }
func (m *refModel) svc(u float64) bool { return u/m.g < lightService }

func newRefModel(c int, p map[string]int, now time.Time) *refModel {
	return &refModel{
		c: c, p: p, epoch: now, now: now, g: 1,
		tHeld: map[string]int{}, tU: map[string]float64{}, tRec: map[string]bool{},
		thHeld: map[[2]string]int{}, thU: map[[2]string]float64{}, thRec: map[[2]string]bool{},
		pHeld: map[[3]string]int{}, mHeld: map[[3]string]int{}, served: map[[4]string]uint64{},
	}
}

func (m *refModel) tick(now time.Time) {
	m.now = now
	if el := now.Sub(m.epoch); el >= rebaseEvery {
		f := math.Exp(-el.Seconds() / tau)
		m.epoch, m.g = now, 1
		for k := range m.tU {
			m.tU[k] *= f
		}
		for k := range m.thU {
			m.thU[k] *= f
		}
		for k := range m.thRec {
			if !m.thActive(k) && m.thU[k]/m.g < forgetService {
				delete(m.thRec, k)
				delete(m.thU, k)
			}
		}
		for tn := range m.tRec {
			hosts := false
			for k := range m.thRec {
				if k[0] == tn {
					hosts = true
				}
			}
			if !hosts && m.tHeld[tn] == 0 && m.tU[tn]/m.g < forgetService {
				delete(m.tRec, tn)
				delete(m.tU, tn)
			}
		}
	}
	m.g = math.Exp(now.Sub(m.epoch).Seconds() / tau)
}

func (m *refModel) queued(match func(*mEntry) bool) int {
	n := 0
	for _, e := range m.entries {
		if (e.state == mWaiting || e.state == mOrphan) && match(e) {
			n++
		}
	}
	return n
}

func (m *refModel) thActive(k [2]string) bool {
	return m.thHeld[k] > 0 || m.queued(func(e *mEntry) bool { return e.th() == k }) > 0
}

func (m *refModel) inUse(host string) int {
	n := 0
	for _, e := range m.entries {
		if e.state == mRunning && (host == "" || e.host == host) {
			n++
		}
	}
	return n
}

func (m *refModel) nHost(host string) int {
	if !m.reservesOn || m.p[host] < 2 {
		return 0
	}
	return max(1, m.p[host]/8)
}

func (m *refModel) nTotal() int {
	if !m.reservesOn || m.c < 2 {
		return 0
	}
	return max(1, m.c/8)
}

func (m *refModel) atCeiling(k [2]string) bool {
	if !m.reservesOn {
		return false
	}
	if m.c > 0 && m.tHeld[k[0]] >= (m.c+1)/2 {
		return true
	}
	p := m.p[k[1]]
	return p > 0 && m.thHeld[k] >= (p+1)/2
}

// headSeq is the oldest waiting request of k.
func (m *refModel) headSeq(k [2]string) uint64 {
	oldest := uint64(math.MaxUint64)
	for _, e := range m.entries {
		if e.state == mWaiting && e.th() == k {
			oldest = min(oldest, e.seq)
		}
	}
	return oldest
}

func (m *refModel) localLess(a, b [2]string) bool {
	if m.thHeld[a] != m.thHeld[b] {
		return m.thHeld[a] < m.thHeld[b]
	}
	if m.thU[a] != m.thU[b] {
		return m.thU[a] < m.thU[b]
	}
	return m.headSeq(a) < m.headSeq(b)
}

func (m *refModel) totalLess(a, b [2]string) bool {
	if m.tHeld[a[0]] != m.tHeld[b[0]] {
		return m.tHeld[a[0]] < m.tHeld[b[0]]
	}
	if m.tU[a[0]] != m.tU[b[0]] {
		return m.tU[a[0]] < m.tU[b[0]]
	}
	return m.localLess(a, b)
}

// eligible is the flows waiting on host below their ceilings.
func (m *refModel) eligible(host string) [][2]string {
	seen := map[[2]string]bool{}
	var out [][2]string
	for _, e := range m.entries {
		k := e.th()
		if e.state == mWaiting && e.host == host && !seen[k] {
			seen[k] = true
			if !m.atCeiling(k) {
				out = append(out, k)
			}
		}
	}
	return out
}

func (m *refModel) hosts() []string {
	var out []string
	for h := range m.p {
		out = append(out, h)
	}
	slices.Sort(out)
	return out
}

func (m *refModel) startable() int {
	s := 0
	for _, h := range m.hosts() {
		q := m.queued(func(e *mEntry) bool { return e.host == h })
		c := q
		if m.p[h] > 0 {
			c = max(0, min(q, m.p[h]-m.nHost(h)-m.inUse(h)))
		}
		s += c
	}
	return s
}

func (m *refModel) run() {
	for _, e := range m.entries {
		if e.state == mOrphan && !e.orphaned() {
			e.state = mWaiting
		}
	}
	for m.pick() {
	}
	for m.startOrphan() {
	}
}

func (m *refModel) pick() bool {
	c := m.c
	if c > 0 && m.inUse("") >= c {
		return false
	}
	holders := c - m.nTotal()
	binding := c > 0 && m.inUse("")+m.startable() >= holders
	totalReserve := m.reservesOn && c > 0 && m.inUse("") >= holders
	share := (c + 1) / 2
	var best, over [2]string
	haveBest, haveOver := false, false
	for _, h := range m.hosts() {
		el := m.eligible(h)
		if len(el) == 0 {
			continue
		}
		p, use := m.p[h], m.inUse(h)
		if p > 0 && use >= p {
			continue
		}
		minBy := func(less func(a, b [2]string) bool) [2]string {
			top := el[0]
			for _, k := range el[1:] {
				if less(k, top) {
					top = k
				}
			}
			return top
		}
		var offer [2]string
		switch {
		case totalReserve:
			offer = minBy(m.totalLess)
			if m.tHeld[offer[0]] != 0 || !m.svc(m.tU[offer[0]]) {
				continue
			}
		case p > 0 && use >= p-m.nHost(h):
			offer = minBy(m.localLess)
			if m.thHeld[offer] != 0 || !m.svc(m.thU[offer]) {
				continue
			}
		case binding:
			offer = minBy(m.totalLess)
		default:
			offer = minBy(m.localLess)
		}
		switch {
		case binding && use >= share:
			over, haveOver = offer, true
		case !haveBest || (binding && m.totalLess(offer, best)) || (!binding && m.localLess(offer, best)):
			best, haveBest = offer, true
		}
	}
	if !haveBest {
		best, haveBest = over, haveOver
	}
	if !haveBest {
		return false
	}
	e := m.next(best)
	if e.orphaned() && len(m.eligible(best[1])) > 1 {
		e.state = mOrphan
		m.orphanings++
		m.fifoEmptied(e)
		return true
	}
	m.start(e)
	return true
}

func (m *refModel) next(k [2]string) *mEntry {
	type agg struct{ head *mEntry }
	byP := map[string]*mEntry{}
	for _, e := range m.entries {
		if e.state == mWaiting && e.th() == k && (byP[e.principal] == nil || e.seq < byP[e.principal].seq) {
			byP[e.principal] = e
		}
	}
	var bp string
	var bpHead *mEntry
	for p, head := range byP {
		ph := m.pHeld[[3]string{k[0], p, k[1]}]
		bh := m.pHeld[[3]string{k[0], bp, k[1]}]
		if bpHead == nil || ph < bh || ph == bh && head.seq < bpHead.seq {
			bp, bpHead = p, head
		}
	}
	byM := map[string]*mEntry{}
	for _, e := range m.entries {
		if e.state == mWaiting && e.th() == k && e.principal == bp && (byM[e.mirror] == nil || e.seq < byM[e.mirror].seq) {
			byM[e.mirror] = e
		}
	}
	var best *mEntry
	for _, head := range byM {
		if best == nil || m.fifoBefore(head, best) {
			best = head
		}
	}
	return best
}

func (m *refModel) fifoBefore(a, b *mEntry) bool {
	ha, hb := m.mHeld[[3]string{a.tenant, a.mirror, a.host}], m.mHeld[[3]string{b.tenant, b.mirror, b.host}]
	if ha != hb {
		return ha < hb
	}
	if sa, sb := m.served[a.fifo()], m.served[b.fifo()]; sa != sb {
		return sa < sb
	}
	return a.seq < b.seq
}

// fifoEmptied forgets a FIFO's round-robin stamp once it has nobody left,
// as the dispatcher forgets the FIFO.
func (m *refModel) fifoEmptied(e *mEntry) {
	if m.queued(func(o *mEntry) bool { return o.state == mWaiting && o.fifo() == e.fifo() }) == 0 {
		delete(m.served, e.fifo())
	}
}

func (m *refModel) start(e *mEntry) {
	tg := tau * m.g
	k := e.th()
	m.tU[e.tenant] -= tg
	m.tHeld[e.tenant]++
	m.thU[k] -= tg
	m.thHeld[k]++
	m.pHeld[[3]string{e.tenant, e.principal, e.host}]++
	m.mHeld[[3]string{e.tenant, e.mirror, e.host}]++
	fromFifo := e.state == mWaiting
	e.state = mRunning
	if fromFifo {
		m.served0++
		m.served[e.fifo()] = m.served0
		m.fifoEmptied(e)
	}
	m.starts = append(m.starts, e.seq)
}

func (m *refModel) startOrphan() bool {
	var best *mEntry
	for _, e := range m.entries {
		if e.state == mOrphan && m.orphanMayStart(e) && (best == nil || e.seq < best.seq) {
			best = e
		}
	}
	if best == nil {
		return false
	}
	m.orphanStarts++
	m.start(best)
	return true
}

func (m *refModel) orphanMayStart(e *mEntry) bool {
	k := e.th()
	if c := m.c; c > 0 {
		use := m.inUse("")
		if use >= c || use >= c-m.nTotal() && !(m.tHeld[e.tenant] == 0 && m.svc(m.tU[e.tenant])) {
			return false
		}
	}
	if p := m.p[e.host]; p > 0 {
		use := m.inUse(e.host)
		if use >= p || use >= p-m.nHost(e.host) && !(m.thHeld[k] == 0 && m.svc(m.thU[k])) {
			return false
		}
	}
	return !m.atCeiling(k)
}

func (m *refModel) release(e *mEntry) {
	tg := tau * m.g
	k := e.th()
	m.tU[e.tenant] += tg
	m.tHeld[e.tenant]--
	m.thU[k] += tg
	m.thHeld[k]--
	m.pHeld[[3]string{e.tenant, e.principal, e.host}]--
	m.mHeld[[3]string{e.tenant, e.mirror, e.host}]--
	e.state = mGone
	m.run()
}

func (m *refModel) cancel(e *mEntry) {
	was := e.state
	e.state = mGone
	if was == mWaiting {
		m.fifoEmptied(e)
	}
	m.run()
}

func (m *refModel) arrive(e *mEntry) {
	if !m.tRec[e.tenant] {
		if e.tenant != "" && !m.reservesOn {
			for other := range m.tRec {
				if other != "" {
					m.reservesOn = true
					break
				}
			}
		}
		m.tRec[e.tenant] = true
	}
	m.thRec[e.th()] = true
	m.seq++
	e.seq = m.seq
	e.state = mWaiting
	m.entries = append(m.entries, e)
	m.run()
}

func (m *refModel) setTenantCount(n int) {
	switch {
	case n >= 2 && !m.reservesOn:
		m.reservesOn = true
	case n == 1 && m.reservesOn:
		m.reservesOn = false
	default:
		return
	}
	m.run()
}

// fits reports whether e can arrive without meeting any bound.
func (m *refModel) fits(e *mEntry) bool {
	p := m.p[e.host]
	if p > 0 && m.queued(func(o *mEntry) bool { return o.th() == e.th() }) >= boundTenantHost*p {
		return false
	}
	pt := p
	for _, o := range m.entries {
		if (o.state == mWaiting || o.state == mOrphan) && o.tenant == e.tenant {
			pt = max(pt, m.p[o.host])
		}
	}
	if pt > 0 && m.queued(func(o *mEntry) bool { return o.tenant == e.tenant }) >= boundTenant*pt {
		return false
	}
	if p > 0 && m.queued(func(o *mEntry) bool { return o.host == e.host }) >= boundHost*p {
		return false
	}
	return m.c <= 0 || m.queued(func(*mEntry) bool { return true }) < boundTotal*m.c
}

// Test 15: the dispatcher's picks equal the brute-force model's, start for
// start, through random arrivals, releases, cancels, orphans, the tenant
// switch and an epoch rebase.
func TestReferenceModel(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { runReferenceModel(t, seed) })
	}
}

func runReferenceModel(t *testing.T, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 15))
	pick := func(xs []int) int { return xs[rng.IntN(len(xs))] }
	c := pick([]int{0, 3, 6, 12})
	p := map[string]int{}
	limits := map[string]HostLimit{}
	for _, host := range []string{"x", "y", "z"} {
		v := pick([]int{1, 2, 4, 8})
		if c > 0 && rng.IntN(4) == 0 {
			v = 0
		}
		p[host] = v
		if v > 0 {
			limits[host] = HostLimit{MaxInflight: v}
		}
	}
	h := newHarness(t, Config{Total: c, QueueWait: 1000 * time.Hour, Limits: limits})
	var real []uint64
	h.d.onStart = func(e *entry) { real = append(real, e.seq) }
	m := newRefModel(c, p, h.clk.Now())

	tenants := []string{"a", "b", "c", "d", ""}
	for step := range 2500 {
		var op string
		switch r := rng.IntN(100); {
		case r < 45:
			e := &mEntry{
				tenant:    tenants[rng.IntN(len(tenants))],
				principal: []string{"p", "q"}[rng.IntN(2)],
				mirror:    []string{"m", "n"}[rng.IntN(2)],
				host:      []string{"x", "y", "z"}[rng.IntN(3)],
				waiters:   new(atomic.Int32),
			}
			if rng.IntN(5) != 0 {
				e.waiters.Store(1)
			}
			if !m.fits(e) {
				continue
			}
			op = "arrive"
			m.tick(h.clk.Now())
			m.arrive(e)
			e.real = h.mustSubmit(h.d, Request{Tenant: e.tenant, Principal: e.principal, Mirror: e.mirror, Host: e.host, Waiters: e.waiters})
		case r < 75:
			running := m.inState(mRunning)
			if len(running) == 0 {
				continue
			}
			op = "release"
			e := running[rng.IntN(len(running))]
			m.tick(h.clk.Now())
			m.release(e)
			e.real.release()
		case r < 80:
			waiting := append(m.inState(mWaiting), m.inState(mOrphan)...)
			if len(waiting) == 0 {
				continue
			}
			op = "cancel"
			e := waiting[rng.IntN(len(waiting))]
			m.tick(h.clk.Now())
			m.cancel(e)
			h.d.cancel(e.real)
		case r < 88:
			waiting := append(m.inState(mWaiting), m.inState(mOrphan)...)
			if len(waiting) == 0 {
				continue
			}
			op = "waiters"
			e := waiting[rng.IntN(len(waiting))]
			e.waiters.Store(1 - e.waiters.Load())
		case r < 92:
			op = "tenants"
			n := pick([]int{1, 2, 3})
			m.tick(h.clk.Now())
			m.setTenantCount(n)
			h.d.SetTenantCount(n)
		default:
			op = "advance"
			d := []time.Duration{time.Second, 10 * time.Second, time.Minute, 7 * time.Minute, 50 * time.Minute}[rng.IntN(5)]
			h.advance(d)
		}
		if !slices.Equal(real, m.starts) {
			t.Fatalf("step %d (%s): dispatcher started %v, model %v", step, op, tail(real), tail(m.starts))
		}
		for _, e := range m.entries {
			if want, got := e.state, h.state(h.d, e.real); !sameState(want, got) {
				t.Fatalf("step %d (%s): request %d in state %d, model %d", step, op, e.seq, got, want)
			}
		}
		if step%50 == 0 {
			checkInvariants(t, h.d)
		}
	}
	if h.clk.Since(start) < 2*rebaseEvery {
		t.Errorf("the run covered %s, want at least two rebases", h.clk.Since(start))
	}
	t.Logf("C %d, P %v: %d starts, %d orphaned, %d orphan starts, over %s", c, p, len(m.starts), m.orphanings, m.orphanStarts, h.clk.Since(start))
}

func (m *refModel) inState(s mState) []*mEntry {
	var out []*mEntry
	for _, e := range m.entries {
		if e.state == s {
			out = append(out, e)
		}
	}
	return out
}

func sameState(m mState, s entryState) bool {
	switch m {
	case mWaiting:
		return s == stateWaiting
	case mOrphan:
		return s == stateOrphan
	case mRunning:
		return s == stateGranted
	}
	return s == stateReleased || s == stateCancelled
}

func tail(s []uint64) []uint64 {
	if len(s) > 12 {
		return s[len(s)-12:]
	}
	return s
}
