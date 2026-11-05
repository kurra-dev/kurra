package fairqueue

import (
	"container/heap"
	"math"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

// Recent service is kept, per tenant and per (tenant, host), as slot-seconds
// decayed with time constant tau. While a record holds h slots its service
// moves toward h·tau, so svc − h·tau decays as e^(−t/tau), and the record
// stores the invariant u = (svc − h·tau)·e^((t − epoch)/tau), which changes
// only when the holding does. Keys compare (held, u) exactly; svc itself,
// h·tau + u·e^((epoch − now)/tau), is read only to tell whether a record is
// light.

type tenant struct {
	id     string
	held   int
	u      float64
	queued int // waiting, orphans included, on every host
	hosts  map[string]*tenantHost
	stats  *tenantCounters
}

// tenantCounters mirror a tenant's TenantStats in atomics, for a scrape to
// read without the dispatcher's lock.
type tenantCounters struct {
	waiting, executing                        atomic.Int64
	reserveStarts, ceilingHolds, orphanDefers atomic.Int64
}

// tenantHost is a tenant's flow and service record on one host. It is
// active, and on its host's queue, while it holds or queues a request; the
// service record stays after, until its service has decayed away.
type tenantHost struct {
	t    *tenant
	host string
	hq   *hostQ // while active

	held    int
	u       float64
	queued  int // orphans included
	waiting int // in FIFOs
	nFifos  int
	headSeq uint64 // the oldest FIFO head's arrival

	principals map[string]*principal
	mirrorHeld map[string]int

	// interval averages the time between the tenant's starts on the host
	// while it had requests waiting there.
	interval     time.Duration
	measured     bool
	lastStart    time.Time
	waitingSince time.Time

	localIdx, totalIdx int // in hq's heaps; -1 when out
	active             bool
	atCeiling          bool // kept out of the heaps by a ceiling
}

type principal struct {
	id    string
	held  int
	fifos map[string]*fifo // by mirror, while it has waiters
}

type fifo struct {
	p          *principal
	mirror     string
	head, tail *entry
	n          int
	served     uint64 // when its head last started, for round-robin
}

// hostQ is what the dispatcher queues and holds on one host.
type hostQ struct {
	key        string
	hs         *hostState
	pCfg, pEff int
	inUse      int
	queued     int // orphans included

	local localHeap
	total totalHeap
	ths   map[*tenantHost]struct{} // active

	orphanHead, orphanTail *entry
	nOrphans               int

	contrib   int  // to the dispatcher's startable
	capped    bool // counted in hs.capped
	scanIdx   int
	orphanIdx int
	skipGen   uint64
}

type entryState uint8

const (
	stateWaiting entryState = iota
	stateOrphan
	stateGranted
	stateRefused
	stateCancelled
	stateReleased
)

type entry struct {
	d        *Dispatcher
	seq      uint64
	th       *tenantHost
	pid      string
	p        *principal // resolved while it queues in a FIFO, and once it starts
	f        *fifo
	mirror   string
	caller   string
	pausable bool
	waiters  *atomic.Int32

	state entryState
	err   error
	ready chan struct{} // closed once the state is settled, if the caller waits
	timer eventclock.Timer
	probe uint64

	prev, next *entry
	released   atomic.Bool
}

func (e *entry) waiting() bool { return e.state == stateWaiting || e.state == stateOrphan }

// orphaned reports whether nobody waits on e's result any more.
func (e *entry) orphaned() bool { return e.waiters != nil && e.waiters.Load() <= 0 }

func (d *Dispatcher) tenantLocked(id string) *tenant {
	if t := d.tenants[id]; t != nil {
		return t
	}
	if id != "" && !d.reservesOn {
		for other := range d.tenants {
			if other != "" {
				d.setReservesLocked(true)
				break
			}
		}
	}
	stats, _ := d.tenantStats.LoadOrStore(id, new(tenantCounters))
	t := &tenant{id: id, hosts: make(map[string]*tenantHost), stats: stats.(*tenantCounters)}
	d.tenants[id] = t
	return t
}

func (t *tenant) hostLocked(host string) *tenantHost {
	if th := t.hosts[host]; th != nil {
		return th
	}
	th := &tenantHost{t: t, host: host, localIdx: -1, totalIdx: -1}
	t.hosts[host] = th
	return th
}

func (d *Dispatcher) hostQLocked(host string, hs *hostState) *hostQ {
	if hq := d.hosts[host]; hq != nil {
		hs.unref()
		return hq
	}
	hq := &hostQ{key: host, hs: hs, ths: make(map[*tenantHost]struct{}), scanIdx: -1, orphanIdx: -1}
	d.hosts[host] = hq
	hq.pCfg = d.configuredCap(host)
	hq.pEff = hs.effective(hq.pCfg)
	return hq
}

// activateLocked puts th on hq's queue once it holds or queues something.
func (d *Dispatcher) activateLocked(th *tenantHost, hq *hostQ) {
	if th.active {
		return
	}
	th.active, th.hq = true, hq
	hq.ths[th] = struct{}{}
}

// settleIdleLocked takes th off its host once it neither holds nor queues.
// An idle host is kept, for its next request, until the hourly sweep.
func (d *Dispatcher) settleIdleLocked(th *tenantHost) {
	if th.active && th.held == 0 && th.queued == 0 {
		delete(th.hq.ths, th)
		th.active, th.hq = false, nil
	}
}

// idleSvc is the recent service of a record holding nothing, with invariant
// u; with h held it would be h·tau more.
func (d *Dispatcher) idleSvc(u float64) float64 { return u / d.g }

func (d *Dispatcher) lightHost(th *tenantHost) bool {
	return th.held == 0 && d.idleSvc(th.u) < lightService
}

func (d *Dispatcher) lightTotal(t *tenant) bool {
	return t.held == 0 && d.idleSvc(t.u) < lightService
}

func (d *Dispatcher) nHost(hq *hostQ) int {
	if !d.reservesOn || hq.pEff < 2 {
		return 0
	}
	return max(1, hq.pEff/8)
}

func (d *Dispatcher) nTotal() int {
	if !d.reservesOn || d.cfg.Total < 2 {
		return 0
	}
	return max(1, d.cfg.Total/8)
}

// atCeilingLocked reports whether th's tenant may start nothing more on its
// host: it holds half the replica, or half the host.
func (d *Dispatcher) atCeilingLocked(th *tenantHost) bool {
	if !d.reservesOn {
		return false
	}
	if c := d.cfg.Total; c > 0 && th.t.held >= (c+1)/2 {
		return true
	}
	p := th.hq.pEff
	return p > 0 && th.held >= (p+1)/2
}

// placeLocked keeps th in its host's heaps while it has requests waiting and
// is below its ceilings, at its current keys.
func (d *Dispatcher) placeLocked(th *tenantHost) {
	hq := th.hq
	if hq == nil {
		return
	}
	want := th.waiting > 0
	held := want && d.atCeilingLocked(th)
	if held && !th.atCeiling {
		d.ceilingHolds.Add(1)
		th.t.stats.ceilingHolds.Add(1)
	}
	th.atCeiling = held
	want = want && !held
	switch in := th.localIdx >= 0; {
	case want && !in:
		heap.Push(&hq.local, th)
		heap.Push(&hq.total, th)
		if hq.local.Len() == 1 {
			hq.scanIdx = len(d.scan)
			d.scan = append(d.scan, hq)
		}
	case !want && in:
		heap.Remove(&hq.local, th.localIdx)
		heap.Remove(&hq.total, th.totalIdx)
		if hq.local.Len() == 0 {
			d.scan = removeHost(d.scan, hq.scanIdx, func(h *hostQ, i int) { h.scanIdx = i })
			hq.scanIdx = -1
		}
	case in:
		heap.Fix(&hq.local, th.localIdx)
		heap.Fix(&hq.total, th.totalIdx)
	}
}

// placeTenantLocked re-keys every active flow of t after its total changed.
func (d *Dispatcher) placeTenantLocked(t *tenant) {
	for _, th := range t.hosts {
		if th.active {
			d.placeLocked(th)
		}
	}
}

func removeHost(s []*hostQ, i int, setIdx func(*hostQ, int)) []*hostQ {
	last := len(s) - 1
	if i != last {
		s[i] = s[last]
		setIdx(s[i], i)
	}
	s[last] = nil
	return s[:last]
}

// contribLocked updates hq's share of startable: what could start there now
// under the holder cap, counting every request queued.
func (d *Dispatcher) contribLocked(hq *hostQ) {
	c := 0
	if d.hosts[hq.key] == hq && !hq.hs.openAt(d.nowNs) {
		c = hq.queued
		if hq.pEff > 0 {
			c = max(0, min(c, hq.pEff-d.nHost(hq)-hq.inUse))
		}
	}
	d.startable += c - hq.contrib
	hq.contrib = c
}

// refreshCapLocked recomputes hq's effective cap, and what follows from it.
func (d *Dispatcher) refreshCapLocked(hq *hostQ) {
	pCfg := d.configuredCap(hq.key)
	pEff := hq.hs.effective(pCfg)
	if pCfg != hq.pCfg || pEff != hq.pEff {
		hq.pCfg, hq.pEff = pCfg, pEff
		for th := range hq.ths {
			d.placeLocked(th)
		}
	}
	markCap(hq)
	d.contribLocked(hq)
}

func (d *Dispatcher) setReservesLocked(on bool) {
	d.reservesOn = on
	for _, hq := range d.hosts {
		for th := range hq.ths {
			d.placeLocked(th)
		}
		d.contribLocked(hq)
	}
}

func (th *tenantHost) principalFor(id string) *principal {
	if p := th.principals[id]; p != nil {
		return p
	}
	if th.principals == nil {
		th.principals = make(map[string]*principal)
	}
	p := &principal{id: id}
	th.principals[id] = p
	return p
}

// fifoFor returns e's FIFO, made if it has none.
func (th *tenantHost) fifoFor(e *entry) *fifo {
	e.p = th.principalFor(e.pid)
	f := e.p.fifos[e.mirror]
	if f == nil {
		f = &fifo{p: e.p, mirror: e.mirror}
		if e.p.fifos == nil {
			e.p.fifos = make(map[string]*fifo)
		}
		e.p.fifos[e.mirror] = f
		th.nFifos++
	}
	return f
}

// pushLocked queues e at the back of its FIFO.
func (d *Dispatcher) pushLocked(e *entry) {
	d.linkLocked(e.th.fifoFor(e), e)
	d.countLocked(e, 1)
}

// linkLocked puts e in f by arrival, which is at the back for a new
// request and near the front for a returning orphan.
func (d *Dispatcher) linkLocked(f *fifo, e *entry) {
	e.f, e.state = f, stateWaiting
	at := f.tail
	for at != nil && at.seq > e.seq {
		at = at.prev
	}
	e.prev = at
	if at == nil {
		e.next = f.head
		f.head = e
	} else {
		e.next = at.next
		at.next = e
	}
	if e.next == nil {
		f.tail = e
	} else {
		e.next.prev = e
	}
	f.n++
	th := e.th
	if th.waiting == 0 {
		th.waitingSince = d.now
	}
	th.waiting++
	if f.head == e {
		th.headSeq = th.oldestHead()
	}
}

// unlinkFifoLocked takes e out of its FIFO.
func (d *Dispatcher) unlinkFifoLocked(e *entry) {
	f, th := e.f, e.th
	wasHead := f.head == e
	if e.prev == nil {
		f.head = e.next
	} else {
		e.prev.next = e.next
	}
	if e.next == nil {
		f.tail = e.prev
	} else {
		e.next.prev = e.prev
	}
	e.prev, e.next, e.f = nil, nil, nil
	f.n--
	th.waiting--
	if f.n == 0 {
		delete(f.p.fifos, f.mirror)
		th.nFifos--
		if f.p.held == 0 && len(f.p.fifos) == 0 {
			delete(th.principals, f.p.id)
		}
	}
	if wasHead {
		th.headSeq = th.oldestHead()
	}
}

func (th *tenantHost) oldestHead() uint64 {
	oldest := uint64(math.MaxUint64)
	for _, p := range th.principals {
		for _, f := range p.fifos {
			oldest = min(oldest, f.head.seq)
		}
	}
	return oldest
}

// countLocked adds delta to the queued counts e is part of.
func (d *Dispatcher) countLocked(e *entry, delta int) {
	th := e.th
	before := th.t.held + th.t.queued
	th.queued += delta
	th.t.queued += delta
	th.t.stats.waiting.Add(int64(delta))
	th.hq.queued += delta
	d.queued += delta
	d.activeLocked(before, th.t.held+th.t.queued)
}

// activeLocked counts a tenant whose held and queued requests went from
// before to after into or out of the active tenants.
func (d *Dispatcher) activeLocked(before, after int) {
	switch {
	case before == 0 && after > 0:
		d.active++
	case before > 0 && after == 0:
		d.active--
	}
}

// orphanLocked moves e from its FIFO to its host's orphan list, by arrival.
func (d *Dispatcher) orphanLocked(e *entry) {
	th, hq := e.th, e.th.hq
	d.unlinkFifoLocked(e)
	e.state = stateOrphan
	at := hq.orphanTail
	for at != nil && at.seq > e.seq {
		at = at.prev
	}
	e.prev = at
	if at == nil {
		e.next = hq.orphanHead
		hq.orphanHead = e
	} else {
		e.next = at.next
		at.next = e
	}
	if e.next == nil {
		hq.orphanTail = e
	} else {
		e.next.prev = e
	}
	if hq.nOrphans++; hq.nOrphans == 1 {
		hq.orphanIdx = len(d.orphaned)
		d.orphaned = append(d.orphaned, hq)
	}
	d.placeLocked(th)
}

func (d *Dispatcher) unlinkOrphanLocked(e *entry) {
	hq := e.th.hq
	if e.prev == nil {
		hq.orphanHead = e.next
	} else {
		e.prev.next = e.next
	}
	if e.next == nil {
		hq.orphanTail = e.prev
	} else {
		e.next.prev = e.prev
	}
	e.prev, e.next = nil, nil
	if hq.nOrphans--; hq.nOrphans == 0 {
		d.orphaned = removeHost(d.orphaned, hq.orphanIdx, func(h *hostQ, i int) { h.orphanIdx = i })
		hq.orphanIdx = -1
	}
}

// unorphanLocked returns e to its FIFO.
func (d *Dispatcher) unorphanLocked(e *entry) {
	d.unlinkOrphanLocked(e)
	d.linkLocked(e.th.fifoFor(e), e)
	d.placeLocked(e.th)
}

// removeLocked takes a waiting e off the queue, holding nothing.
func (d *Dispatcher) removeLocked(e *entry) {
	th, hq := e.th, e.th.hq
	if e.state == stateOrphan {
		d.unlinkOrphanLocked(e)
	} else {
		d.unlinkFifoLocked(e)
	}
	d.countLocked(e, -1)
	d.placeLocked(th)
	d.contribLocked(hq)
	d.settleIdleLocked(th)
}

// settleLocked writes e's outcome once, waking its caller if it waits.
func (d *Dispatcher) settleLocked(e *entry, st entryState, err error) {
	e.state, e.err = st, err
	if e.ready != nil {
		d.counter.Add(1)
		close(e.ready)
	}
}

// startLocked gives e a slot.
func (d *Dispatcher) startLocked(e *entry) {
	th, t, hq := e.th, e.th.t, e.th.hq
	if e.state == stateOrphan {
		// Its principal may have gone, and come back, while it was off the
		// FIFOs.
		e.p = th.principalFor(e.pid)
	}
	tg := tau * d.g
	t.u -= tg
	t.held++
	t.stats.executing.Add(1)
	th.u -= tg
	th.held++
	e.p.held++
	if th.mirrorHeld == nil {
		th.mirrorHeld = make(map[string]int)
	}
	th.mirrorHeld[e.mirror]++
	hq.inUse++
	d.inUse++
	if !th.lastStart.IsZero() {
		sample := d.now.Sub(maxTime(th.lastStart, th.waitingSince))
		if th.measured {
			th.interval += (sample - th.interval) / 8
		} else {
			th.interval, th.measured = sample, true
		}
	}
	th.lastStart = d.now
	if e.state == stateOrphan {
		d.unlinkOrphanLocked(e)
	} else {
		d.served++
		e.f.served = d.served
		d.unlinkFifoLocked(e)
	}
	d.countLocked(e, -1)
	d.placeTenantLocked(t)
	d.contribLocked(hq)
	markCap(hq)
	if d.onStart != nil {
		d.onStart(e)
	}
	d.settleLocked(e, stateGranted, nil)
}

// finishLocked takes back e's slot, and reports whether it freed the
// half-open probe without an outcome.
func (d *Dispatcher) finishLocked(e *entry) bool {
	th, t, hq := e.th, e.th.t, e.th.hq
	if hq.pEff > 0 && hq.inUse >= hq.pEff {
		hq.hs.atCap.Store(true)
	}
	tg := tau * d.g
	t.u += tg
	t.held--
	t.stats.executing.Add(-1)
	d.activeLocked(t.held+t.queued+1, t.held+t.queued)
	th.u += tg
	th.held--
	if e.p.held--; e.p.held == 0 && len(e.p.fifos) == 0 {
		delete(th.principals, e.p.id)
	}
	if th.mirrorHeld[e.mirror]--; th.mirrorHeld[e.mirror] == 0 {
		delete(th.mirrorHeld, e.mirror)
	}
	hq.inUse--
	d.inUse--
	e.state = stateReleased
	markCap(hq)
	d.placeTenantLocked(t)
	d.contribLocked(hq)
	d.settleIdleLocked(th)
	return hq.hs.probeEnded(e.probe)
}

// markCap tells the host's adaptive cap whether hq runs at its cap now, and
// that it did this period if so.
func markCap(hq *hostQ) {
	at := hq.pEff > 0 && hq.inUse >= hq.pEff
	if at {
		hq.hs.atCap.Store(true)
	}
	if at != hq.capped {
		hq.capped = at
		if at {
			hq.hs.capped.Add(1)
		} else {
			hq.hs.capped.Add(-1)
		}
	}
}

// estimate is how long a request with k ahead of it in th's turn is
// expected to wait; 0 without a measure.
func (th *tenantHost) estimate(k int) time.Duration {
	return time.Duration(k+1) * th.interval
}

// rebaseLocked moves the epoch to now, scaling every u by f, and forgets
// idle hosts and the idle records whose service has decayed away.
func (d *Dispatcher) rebaseLocked(now time.Time, f float64) {
	for key, hq := range d.hosts {
		if hq.inUse == 0 && hq.queued == 0 {
			delete(d.hosts, key)
			hq.hs.unref()
		}
	}
	d.epoch, d.g = now, 1
	for id, t := range d.tenants {
		t.u *= f
		for host, th := range t.hosts {
			th.u *= f
			if !th.active && d.idleSvc(th.u) < forgetService {
				delete(t.hosts, host)
			}
		}
		if len(t.hosts) == 0 && t.held == 0 && d.idleSvc(t.u) < forgetService {
			delete(d.tenants, id)
		}
	}
	// Scaling keeps every order but can round two u into a tie, which the
	// next key may order the other way: rebuild the heaps.
	for _, hq := range d.hosts {
		heap.Init(&hq.local)
		heap.Init(&hq.total)
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// localHeap orders a host's waiting tenants by what they hold there, then
// their recent service there, then their oldest request.
type localHeap []*tenantHost

func localLess(a, b *tenantHost) bool {
	if a.held != b.held {
		return a.held < b.held
	}
	if a.u != b.u {
		return a.u < b.u
	}
	return a.headSeq < b.headSeq
}

func (h localHeap) Len() int           { return len(h) }
func (h localHeap) Less(i, j int) bool { return localLess(h[i], h[j]) }
func (h localHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].localIdx, h[j].localIdx = i, j
}
func (h *localHeap) Push(x any) {
	th, _ := x.(*tenantHost)
	th.localIdx = len(*h)
	*h = append(*h, th)
}
func (h *localHeap) Pop() any {
	old := *h
	th := old[len(old)-1]
	old[len(old)-1] = nil
	th.localIdx = -1
	*h = old[:len(old)-1]
	return th
}

func (h localHeap) top() *tenantHost {
	if len(h) == 0 {
		return nil
	}
	return h[0]
}

// totalHeap orders them by what their tenant holds across hosts, then its
// recent service, then the local key.
type totalHeap []*tenantHost

func totalLess(a, b *tenantHost) bool {
	if a.t.held != b.t.held {
		return a.t.held < b.t.held
	}
	if a.t.u != b.t.u {
		return a.t.u < b.t.u
	}
	return localLess(a, b)
}

func (h totalHeap) Len() int           { return len(h) }
func (h totalHeap) Less(i, j int) bool { return totalLess(h[i], h[j]) }
func (h totalHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].totalIdx, h[j].totalIdx = i, j
}
func (h *totalHeap) Push(x any) {
	th, _ := x.(*tenantHost)
	th.totalIdx = len(*h)
	*h = append(*h, th)
}
func (h *totalHeap) Pop() any {
	old := *h
	th := old[len(old)-1]
	old[len(old)-1] = nil
	th.totalIdx = -1
	*h = old[:len(old)-1]
	return th
}

func (h totalHeap) top() *tenantHost {
	if len(h) == 0 {
		return nil
	}
	return h[0]
}
