package fairqueue

// Waiting bounds, in multiples of the effective caps: per (tenant, host),
// per tenant, per host and per replica.
const (
	boundTenantHost = 2
	boundTenant     = 8
	boundHost       = 8
	boundTotal      = 8
)

// submitLocked admits req, refusing it with the host's state, a full
// bound or a wait estimate past the queue wait, then queues it and runs a
// dispatch. It takes over the reference to hs.
func (d *Dispatcher) submitLocked(req Request, hs *hostState) (*entry, error) {
	hq := d.hostQLocked(req.Host, hs)
	if err := hostRefusal(hq.hs, req.Caller, d.now); err != nil {
		d.dropIfIdleLocked(hq)
		return nil, err
	}
	t := d.tenantLocked(req.Tenant)
	th := t.hostLocked(req.Host)
	d.activateLocked(th, hq)

	victims, err := d.admitLocked(req, th)
	if err != nil {
		d.settleIdleLocked(th)
		return nil, err
	}
	for _, v := range victims {
		vth := v.th
		busy := d.busyLocked(ReasonEvicted, vth, vth.waiting)
		d.removeLocked(v)
		d.settleLocked(v, stateRefused, busy)
	}

	d.seq++
	e := &entry{d: d, seq: d.seq, th: th, pid: req.Principal, mirror: req.Mirror, caller: req.Caller, waiters: req.Waiters}
	d.pushLocked(e)
	d.placeLocked(th)
	d.contribLocked(hq)
	d.runLocked()
	return e, nil
}

// dropIfIdleLocked forgets hq once nothing is held or queued there.
func (d *Dispatcher) dropIfIdleLocked(hq *hostQ) {
	if hq.inUse == 0 && hq.queued == 0 && d.hosts[hq.key] == hq {
		delete(d.hosts, hq.key)
		d.startable -= hq.contrib
		hq.contrib = 0
		hq.hs.unref()
	}
}

// admitLocked checks req, arriving for th, against every bound and the wait
// estimate, and returns the requests to evict so that it fits. It evicts
// only when the arrival is then accepted.
func (d *Dispatcher) admitLocked(req Request, th *tenantHost) ([]*entry, error) {
	hq, t := th.hq, th.t
	p := hq.pEff
	if p > 0 && th.queued >= boundTenantHost*p {
		return nil, d.busyLocked(ReasonTenantQueueFull, th, th.waiting)
	}
	var own *fifo
	if pr := th.principals[req.Principal]; pr != nil {
		own = pr.fifos[req.Mirror]
	}
	ownLen := 0
	if own != nil {
		ownLen = own.n
	}
	ev := evictions{}

	if pt := d.tenantCapLocked(t, p); pt > 0 && t.queued >= boundTenant*pt {
		longest := d.longestFifoLocked(t)
		if longest == nil || ownLen >= longest.n {
			return nil, d.busyLocked(ReasonTenantQueueFull, th, th.waiting)
		}
		var nw newest
		for e := longest.head; e != nil; e = e.next {
			nw.see(e, &ev)
		}
		ev.add(nw.pick())
	}
	if p > 0 && hq.queued-ev.onHost(hq) >= boundHost*p {
		v := d.fairVictimLocked(th, boundHost*p, &ev, true)
		if v == nil {
			return nil, d.busyLocked(ReasonHostQueueFull, th, th.waiting)
		}
		ev.add(v)
	}
	if c := d.cfg.Total; c > 0 && d.queued-len(ev.list) >= boundTotal*c {
		v := d.fairVictimLocked(th, boundTotal*c, &ev, false)
		if v == nil {
			return nil, d.busyLocked(ReasonQueueFull, th, th.waiting)
		}
		ev.add(v)
	}

	if d.cfg.QueueWait > 0 && th.waiting > 0 && th.measured {
		nf := th.nFifos
		if own == nil {
			nf++
		}
		k := min(ownLen*nf, th.waiting)
		if est := th.estimate(k); est > d.cfg.QueueWait {
			return nil, &Busy{Reason: ReasonWaitEstimate, RetryAfter: d.retryAfter(est)}
		}
	}
	return ev.list, nil
}

// tenantCapLocked is the P of t's own bound: the largest effective cap of
// the hosts it waits on, the arrival's included.
func (d *Dispatcher) tenantCapLocked(t *tenant, p int) int {
	for _, th := range t.hosts {
		if th.active && th.queued > 0 {
			p = max(p, th.hq.pEff)
		}
	}
	return p
}

func (d *Dispatcher) longestFifoLocked(t *tenant) *fifo {
	var longest *fifo
	for _, th := range t.hosts {
		if !th.active {
			continue
		}
		for _, p := range th.principals {
			for _, f := range p.fifos {
				if longest == nil || f.n > longest.n || f.n == longest.n && f.tail.seq > longest.tail.seq {
					longest = f
				}
			}
		}
	}
	return longest
}

// evictions is the requests an arrival will evict, at most one per bound.
type evictions struct{ list []*entry }

func (ev *evictions) add(e *entry) { ev.list = append(ev.list, e) }

func (ev *evictions) has(e *entry) bool {
	for _, v := range ev.list {
		if v == e {
			return true
		}
	}
	return false
}

func (ev *evictions) onHost(hq *hostQ) int {
	n := 0
	for _, v := range ev.list {
		if v.th.hq == hq {
			n++
		}
	}
	return n
}

func (ev *evictions) ofFlow(th *tenantHost) int {
	n := 0
	for _, v := range ev.list {
		if v.th == th {
			n++
		}
	}
	return n
}

func (ev *evictions) ofTenant(t *tenant) int {
	n := 0
	for _, v := range ev.list {
		if v.th.t == t {
			n++
		}
	}
	return n
}

// fairVictimLocked picks whom a full host (onHost) or replica bound evicts
// for an arrival of th: only while the arrival's tenant has less than its
// fair share of the bound, bound ÷ the tenants waiting in scope with the
// arrival's counted, and the tenant with the most has more. The victim is
// that tenant's newest request nobody waits on, else its newest.
func (d *Dispatcher) fairVictimLocked(th *tenantHost, bound int, ev *evictions, onHost bool) *entry {
	n, mine := 0, 0
	var most []*tenantHost // the flows of the tenant with the most in scope
	mostN := 0
	mostID := ""
	consider := func(id string, queued int, flows []*tenantHost) {
		if queued <= 0 {
			return
		}
		n++
		if queued > mostN || queued == mostN && id < mostID {
			most, mostN, mostID = flows, queued, id
		}
	}
	if onHost {
		for other := range th.hq.ths {
			q := other.queued - ev.ofFlow(other)
			if other == th {
				mine = q
			}
			consider(other.t.id, q, []*tenantHost{other})
		}
	} else {
		for _, t := range d.tenants {
			q := t.queued - ev.ofTenant(t)
			if t == th.t {
				mine = q
			}
			if q > 0 {
				var flows []*tenantHost
				for _, f := range t.hosts {
					if f.active && f.queued > 0 {
						flows = append(flows, f)
					}
				}
				consider(t.id, q, flows)
			}
		}
	}
	if mine == 0 {
		n++
	}
	fair := float64(bound) / float64(n)
	if float64(mine) >= fair || float64(mostN) <= fair {
		return nil
	}
	var nw newest
	for _, f := range most {
		for _, p := range f.principals {
			for _, ff := range p.fifos {
				for e := ff.head; e != nil; e = e.next {
					nw.see(e, ev)
				}
			}
		}
		for e := f.hq.orphanHead; e != nil; e = e.next {
			if e.th == f {
				nw.see(e, ev)
			}
		}
	}
	return nw.pick()
}

// newest finds the newest request seen, preferring one nobody waits on.
type newest struct{ any, idle *entry }

func (n *newest) see(e *entry, ev *evictions) {
	if ev.has(e) {
		return
	}
	if n.any == nil || e.seq > n.any.seq {
		n.any = e
	}
	if e.orphaned() && (n.idle == nil || e.seq > n.idle.seq) {
		n.idle = e
	}
}

func (n *newest) pick() *entry {
	if n.idle != nil {
		return n.idle
	}
	return n.any
}
