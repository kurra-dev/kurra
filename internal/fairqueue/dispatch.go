package fairqueue

// runLocked starts requests until nothing more may start: orphans whose
// clients came back return to their FIFOs first, then each pick starts the
// fairest allowed request, then orphans take what is left.
func (d *Dispatcher) runLocked() {
	if d.deferRuns {
		return
	}
	d.returnOrphansLocked()
	d.runGen++
	for d.pickLocked() {
	}
	for d.startOrphanLocked() {
	}
}

func (d *Dispatcher) returnOrphansLocked() {
	for i := 0; i < len(d.orphaned); {
		hq := d.orphaned[i]
		for e := hq.orphanHead; e != nil; {
			next := e.next
			if !e.orphaned() {
				d.unorphanLocked(e)
			}
			e = next
		}
		if hq.nOrphans > 0 {
			i++ // else it left d.orphaned, and another took index i
		}
	}
}

// pickLocked makes one pick, and reports whether it did anything. Each host
// with room offers one tenant. While the replica total binds, the offer
// with the least total key wins; otherwise the least local key does.
func (d *Dispatcher) pickLocked() bool {
	c := d.cfg.Total
	if c > 0 && d.inUse >= c {
		return false
	}
	holders := c - d.nTotal()
	binding := c > 0 && d.inUse+d.startable >= holders
	totalReserve := d.reservesOn && c > 0 && d.inUse >= holders
	share := (c + 1) / 2

	var best, overShare *tenantHost
	var bestReserve, overReserve bool
	skips, held := int64(0), int64(0)
	for _, hq := range d.scan {
		if hq.skipGen == d.runGen {
			continue
		}
		th, reserve, heldBack := d.offerLocked(hq, binding, totalReserve)
		switch {
		case th == nil:
			if heldBack {
				held++
			} else {
				skips++
			}
		case binding && hq.inUse >= share:
			// A host holding its share of the total takes more only when no
			// other host wants it.
			overShare, overReserve = th, reserve
		case best == nil || (binding && totalLess(th, best)) || (!binding && localLess(th, best)):
			best, bestReserve = th, reserve
		}
	}
	if skips > 0 {
		d.hostSkips.Add(skips)
	}
	if held > 0 {
		d.reserveFull.Add(held)
	}
	if best == nil {
		best, bestReserve = overShare, overReserve
	}
	if best == nil {
		return false
	}
	hq := best.hq
	e := best.nextLocked()
	if busy := hostRefusal(hq.hs, e.caller, e.pausable, d.now); busy != nil {
		d.removeLocked(e)
		d.settleLocked(e, stateRefused, busy)
		return true
	}
	if e.orphaned() && hq.othersWaiting(best) {
		d.orphanLocked(e)
		d.orphanDefers.Add(1)
		best.t.stats.orphanDefers.Add(1)
		return true
	}
	if !d.takeProbeLocked(hq, e) {
		hq.skipGen = d.runGen
		return true
	}
	if binding {
		d.totalBinding.Add(1)
	}
	if bestReserve {
		d.reserveStarts.Add(1)
		best.t.stats.reserveStarts.Add(1)
	}
	d.startLocked(e)
	return true
}

// offerLocked is hq's candidate: none while it is full or cut off; the top
// of the total order, if light on the replica, while the total is inside its
// reserve; the top of the local order, if light on hq, while hq is inside
// its own; else the top of the order the regime picks by. reserve is set for
// a candidate a reserve let through, and heldBack when a reserve kept the
// top back.
func (d *Dispatcher) offerLocked(hq *hostQ, binding, totalReserve bool) (th *tenantHost, reserve, heldBack bool) {
	if hq.hs.openAt(d.nowNs) || hq.hs.halfOpenAt(d.nowNs) && hq.hs.probe.Load() != 0 {
		return nil, false, false
	}
	p := hq.pEff
	if p > 0 && hq.inUse >= p {
		return nil, false, false
	}
	if totalReserve {
		if top := hq.total.top(); top != nil && d.lightTotal(top.t) {
			return top, true, false
		}
		return nil, false, true
	}
	if p > 0 && hq.inUse >= p-d.nHost(hq) {
		if top := hq.local.top(); top != nil && d.lightHost(top) {
			return top, true, false
		}
		return nil, false, true
	}
	if binding {
		return hq.total.top(), false, false
	}
	return hq.local.top(), false, false
}

// othersWaiting reports whether a tenant other than th's waits on hq below
// its ceilings.
func (hq *hostQ) othersWaiting(th *tenantHost) bool {
	n := hq.local.Len()
	return n > 1 || n == 1 && hq.local[0] != th
}

// nextLocked is th's next request: from the principal holding the fewest on
// the host, then its mirror holding the fewest, round-robin on ties, the
// head of that FIFO.
func (th *tenantHost) nextLocked() *entry {
	var bp *principal
	var bpHead uint64
	for _, p := range th.principals {
		if len(p.fifos) == 0 {
			continue
		}
		head := uint64(0)
		for _, f := range p.fifos {
			if head == 0 || f.head.seq < head {
				head = f.head.seq
			}
		}
		if bp == nil || p.held < bp.held || p.held == bp.held && head < bpHead {
			bp, bpHead = p, head
		}
	}
	var bf *fifo
	for _, f := range bp.fifos {
		if bf == nil || fifoBefore(th, f, bf) {
			bf = f
		}
	}
	return bf.head
}

func fifoBefore(th *tenantHost, a, b *fifo) bool {
	ha, hb := th.mirrorHeld[a.mirror], th.mirrorHeld[b.mirror]
	if ha != hb {
		return ha < hb
	}
	if a.served != b.served {
		return a.served < b.served
	}
	return a.head.seq < b.head.seq
}

// takeProbeLocked lets e be the probe of a half-open host, and reports
// whether e may start.
func (d *Dispatcher) takeProbeLocked(hq *hostQ, e *entry) bool {
	if !hq.hs.halfOpenAt(d.nowNs) {
		return true
	}
	token := d.table.probeSeq.Add(1)
	if !hq.hs.probe.CompareAndSwap(0, token) {
		return false
	}
	e.probe = token
	return true
}

// startOrphanLocked starts the oldest orphan, on any host, that may start,
// and reports whether it did anything.
func (d *Dispatcher) startOrphanLocked() bool {
	var best *entry
	for _, hq := range d.orphaned {
		if hq.skipGen == d.runGen {
			continue
		}
		for e := hq.orphanHead; e != nil; e = e.next {
			if d.orphanMayStartLocked(e) {
				if best == nil || e.seq < best.seq {
					best = e
				}
				break
			}
		}
	}
	if best == nil {
		return false
	}
	hq := best.th.hq
	if busy := hostRefusal(hq.hs, best.caller, best.pausable, d.now); busy != nil {
		d.removeLocked(best)
		d.settleLocked(best, stateRefused, busy)
		return true
	}
	if !d.takeProbeLocked(hq, best) {
		hq.skipGen = d.runGen
		return true
	}
	d.startLocked(best)
	return true
}

// orphanMayStartLocked applies the caps, reserves and ceilings to e.
func (d *Dispatcher) orphanMayStartLocked(e *entry) bool {
	th, hq := e.th, e.th.hq
	if hq.hs.openAt(d.nowNs) || hq.hs.halfOpenAt(d.nowNs) && hq.hs.probe.Load() != 0 {
		return false
	}
	if c := d.cfg.Total; c > 0 {
		if d.inUse >= c || d.inUse >= c-d.nTotal() && !d.lightTotal(th.t) {
			return false
		}
	}
	if p := hq.pEff; p > 0 {
		if hq.inUse >= p || hq.inUse >= p-d.nHost(hq) && !d.lightHost(th) {
			return false
		}
	}
	return !d.atCeilingLocked(th)
}

// refuseHostLocked refuses what waits on hq that its state no longer lets
// through: everything while the breaker is open, and a paused caller's
// requests.
func (d *Dispatcher) refuseHostLocked(hq *hostQ) {
	open := hq.hs.openAt(d.nowNs)
	if !open && hq.hs.pauses.Load() == nil {
		return
	}
	var refused []*entry
	for th := range hq.ths {
		for _, p := range th.principals {
			for _, f := range p.fifos {
				for e := f.head; e != nil; e = e.next {
					refused = append(refused, e)
				}
			}
		}
	}
	for e := hq.orphanHead; e != nil; e = e.next {
		refused = append(refused, e)
	}
	for _, e := range refused {
		if busy := hostRefusal(hq.hs, e.caller, e.pausable, d.now); busy != nil {
			d.removeLocked(e)
			d.settleLocked(e, stateRefused, busy)
		}
	}
}
