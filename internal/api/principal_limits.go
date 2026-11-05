package api

import (
	"context"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// A tenant's inbound limits are shared between its principals (a user, a
// service principal, a token alone; see auth.PrincipalKey), so one CI fleet
// cannot take every slot of its tenant's concurrency from the tenant's
// developers. A quarter of the concurrency, R, is a reserve: a principal
// holding R or more takes a slot only while the tenant holds fewer than L - R,
// unless no principal holding fewer than R has wanted one in the last
// principalWantWindow. A tenant with one principal, or with nobody light
// wanting, loses nothing.
//
// The request rate keeps a quarter of the burst, Q, the same way: a principal
// that took Q or more tokens in the last principalWantWindow takes one that
// leaves fewer than Q in the tenant's bucket only while no principal that took
// fewer was refused one in that window. Otherwise its token is refunded.
//
// A request waiting on a fill parks: it hands its slot back until the fill
// has bytes for it, then waits for one again under the same rule, the
// principal resumed fewest times first. A tenant has at most 4L requests
// parked, and a principal 2L; beyond that a request is refused, queue_full.

const (
	// principalWantWindow is how long a light principal refused a slot, or
	// one that stopped waiting for one, holds the heavy ones out of the
	// reserve.
	principalWantWindow = 10 * time.Second
	// principalIdle is how long a principal holding and waiting for nothing
	// is remembered.
	principalIdle = 10 * time.Minute
	// principalSweepEvery is how often idle principals are looked for.
	principalSweepEvery = time.Minute
)

// Reasons of an inbound refusal, as RateLimitRejections counts them.
const (
	rejectRPS                  = "rps"
	rejectConcurrency          = "concurrency"
	rejectPrincipalRPS         = "principal_rps"
	rejectPrincipalConcurrency = "principal_concurrency"
	rejectQueueFull            = "queue_full"
)

// PrincipalLimits keeps, per tenant, what each principal holds of the
// tenant's inbound concurrency on this replica, how many of the tenant's
// request tokens it took lately, and the requests it has parked. Build one per
// process with NewPrincipalLimits and share it between every route; with
// none, a tenant's limits are not shared out and nothing parks.
type PrincipalLimits struct {
	// tenants maps a tenant id to its *limitTenant. A sync.Map, as every
	// request of a tenant reads the same key and a read takes no lock.
	tenants   sync.Map
	nextSweep atomic.Int64 // unix nanoseconds
	// now is the clock; nil is time.Now.
	now func() time.Time
	// parks, resumes and parkRefusals count requests parked, resumed and
	// refused for a full parked cap.
	parks, resumes, parkRefusals atomic.Int64
}

// NewPrincipalLimits returns a PrincipalLimits that has seen no request.
func NewPrincipalLimits() *PrincipalLimits {
	return &PrincipalLimits{}
}

// EachTenant calls fn with each tenant this replica keeps limits for, how
// many of its requests hold a slot of its inbound concurrency and how many
// are parked, read without the tenant's lock.
func (l *PrincipalLimits) EachTenant(fn func(tenantID string, held, parked int64)) {
	l.tenants.Range(func(k, v any) bool {
		t := v.(*limitTenant)
		fn(k.(string), t.heldNow.Load(), t.parkedNow.Load())
		return true
	})
}

// tenant is tenantID's state, if it has any.
func (l *PrincipalLimits) tenant(tenantID string) (*limitTenant, bool) {
	t, ok := l.tenants.Load(tenantID)
	if !ok {
		return nil, false
	}
	return t.(*limitTenant), true
}

func (l *PrincipalLimits) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// limitTenant is one tenant's principals.
type limitTenant struct {
	l  *PrincipalLimits
	mu sync.Mutex
	// gone is set once a sweep has dropped the tenant; a request that finds
	// it looks the tenant up again.
	gone       bool
	principals map[string]*limitPrincipal
	// slotWants is when principals holding fewer than the reserve were last
	// refused a slot or stopped waiting for one; tokenWants when principals
	// that took fewer than a quarter of the burst in the window were last
	// refused a token.
	slotWants, tokenWants wantRecord
	// parked counts the tenant's parked requests, waiting ones included;
	// waiting lists the principals with a request waiting, in no order.
	parked  int
	waiting []*limitPrincipal
	// turn is the turn of the principal resumed last, and seq numbers the
	// waiting requests in arrival order.
	turn, seq uint64
	// retry runs the queue again once the light principals' window closes.
	retry *time.Timer
	// heldNow and parkedNow mirror the requests holding a slot and parked,
	// for a scrape to read without mu.
	heldNow, parkedNow atomic.Int64
}

// limitPrincipal is what one principal of a tenant holds, has parked and
// waits for, and the tokens it took lately.
type limitPrincipal struct {
	held, parked int
	waiters      []*limitWaiter // in arrival order
	// turn counts the principal's resumes, starting from the tenant's turn
	// when it begins to wait, so the principal resumed fewest goes first.
	turn   uint64
	tokens tokenWindow
	seen   time.Time
}

// limitWaiter is a parked request waiting for a slot.
type limitWaiter struct {
	s       *inboundSlot
	seq     uint64
	granted bool
	ready   chan struct{}
}

// wantRecord is when the two principals that last wanted a share of a reserve
// did so, so that a principal is held out of it only by another's want: one
// alone loses nothing.
type wantRecord struct {
	last, prev     *limitPrincipal
	lastAt, prevAt time.Time
}

func (r *wantRecord) note(p *limitPrincipal, now time.Time) {
	if r.last != p {
		r.prev, r.prevAt = r.last, r.lastAt
		r.last = p
	}
	r.lastAt = now
}

// byOther is when a principal other than p last wanted, zero if none did.
func (r *wantRecord) byOther(p *limitPrincipal) time.Time {
	if r.last != p {
		return r.lastAt
	}
	return r.prevAt
}

// tokenWindow counts tokens taken over the last principalWantWindow, a second
// at a time.
type tokenWindow struct {
	last int64 // the unix second counted in n[last%len(n)]
	n    [10]int32
}

// roll forgets the seconds before the window that ends at sec.
func (w *tokenWindow) roll(sec int64) {
	if sec <= w.last {
		return
	}
	if sec-w.last >= int64(len(w.n)) {
		w.n = [10]int32{}
	} else {
		for s := w.last + 1; s <= sec; s++ {
			w.n[s%int64(len(w.n))] = 0
		}
	}
	w.last = sec
}

func (w *tokenWindow) add(now time.Time) {
	sec := now.Unix()
	w.roll(sec)
	w.n[sec%int64(len(w.n))]++
}

func (w *tokenWindow) count(now time.Time) int {
	w.roll(now.Unix())
	total := 0
	for _, n := range w.n {
		total += int(n)
	}
	return total
}

// inboundRefusal is a request the inbound limits refused, for the response's
// Retry-After and X-RateLimit-* headers.
type inboundRefusal struct {
	reason     string
	retryAfter time.Duration
	limit      int // the burst, as X-RateLimit-Limit reports it
	remaining  int
	tenant     string // set on a park refusal, which is counted apart from admit
}

func (e *inboundRefusal) Error() string { return "api: refused by the inbound limits: " + e.reason }

// inboundSlot is a request's place in its tenant's inbound concurrency, and
// the cache.InboundSlot its context carries. It is that context too: Context
// is the request's context before it, set once before the slot is shared, and
// Value answers the slot for cache's key, so carrying the slot allocates
// nothing more. Its other fields are t's, under t.mu.
type inboundSlot struct {
	context.Context
	t        *limitTenant
	p        *limitPrincipal
	tenantID string
	backend  ratelimit.Concurrency
	limit    int // as the tenant's settings give it, before the backend's share
	burst    int
	release  func() // the backend's, while a slot is held
	parked   bool
}

// Value is s for cache's inbound slot key, else the request context's value.
func (s *inboundSlot) Value(key any) any {
	if cache.IsInboundSlotKey(key) {
		return cache.InboundSlot(s)
	}
	return s.Context.Value(key)
}

// reserveOf is the reserve of an effective concurrency limit: a quarter,
// rounded up, and at least one.
func reserveOf(limit int) int { return max(1, (limit+3)/4) }

// mayTake reports whether p may take one of t's slots, limit of them of which
// reserve are kept for light principals, inUse held. t.mu must be held.
func (t *limitTenant) mayTake(p *limitPrincipal, inUse, limit, reserve int, now time.Time) bool {
	switch {
	case inUse >= limit:
		return false
	case inUse < limit-reserve || p.held < reserve:
		return true
	}
	return !t.lightWanting(p, now)
}

// lightWanting reports whether a light principal other than p waits for a
// slot, or wanted one within principalWantWindow. t.mu must be held.
func (t *limitTenant) lightWanting(p *limitPrincipal, now time.Time) bool {
	if now.Sub(t.slotWants.byOther(p)) < principalWantWindow {
		return true
	}
	for _, q := range t.waiting {
		if q != p && q.light() {
			return true
		}
	}
	return false
}

// light reports whether p, which has a request waiting, holds fewer than the
// reserve. t.mu must be held.
func (p *limitPrincipal) light() bool {
	s := p.waiters[0].s
	return p.held < reserveOf(s.backend.Limit(s.limit))
}

// lock returns tenantID's state, locked, and principal's within it.
func (l *PrincipalLimits) lock(tenantID, principal string, now time.Time) (*limitTenant, *limitPrincipal) {
	var t *limitTenant
	for {
		var ok bool
		if t, ok = l.tenant(tenantID); !ok {
			v, loaded := l.tenants.LoadOrStore(tenantID, &limitTenant{l: l, principals: map[string]*limitPrincipal{}})
			t = v.(*limitTenant)
			if !loaded {
				l.sweepIfDue(now)
			}
		}
		t.mu.Lock()
		if !t.gone {
			break
		}
		t.mu.Unlock()
	}
	p := t.principals[principal]
	if p == nil {
		p = &limitPrincipal{}
		t.principals[principal] = p
	}
	p.seen = now
	return t, p
}

// admit takes a token of tenantID's request rate from tokens and a slot of its
// concurrency from slots for principal, each under its reserve rule. An
// admitted request costs tokens one call, Allow; a principal held out of the
// rate's reserve costs a second, the Refund. A rate of 0 or less, or a
// concurrency of 0 or less, is that limit off; with the concurrency off an
// admitted request holds no slot, nil.
func (l *PrincipalLimits) admit(tenantID, principal string, tokens ratelimit.Limiter, slots ratelimit.Concurrency, rps float64, burst, limit int) (*inboundSlot, *inboundRefusal) {
	allowed, retryAfter, remaining := tokens.Allow(tenantID, rps, float64(burst))
	if rps <= 0 && limit <= 0 {
		return nil, nil
	}
	now := l.clock()
	// Made before the lock, so the tenant's other requests do not wait on it.
	slot := &inboundSlot{tenantID: tenantID, backend: slots, limit: limit, burst: burst}
	t, p := l.lock(tenantID, principal, now)
	if refused := t.rate(p, allowed, retryAfter, remaining, rps, burst, now); refused != nil {
		t.mu.Unlock()
		if r, ok := tokens.(ratelimit.Refunder); ok && refused.reason == rejectPrincipalRPS {
			r.Refund(tenantID, rps, float64(burst))
		}
		return nil, refused
	}
	defer t.mu.Unlock()
	if limit <= 0 {
		return nil, nil
	}
	slot.t, slot.p = t, p
	return t.acquire(slot, now)
}

// rate decides on p's token, which the tenant's bucket gave (allowed, with
// remaining left) or not. t.mu must be held.
func (t *limitTenant) rate(p *limitPrincipal, allowed bool, retryAfter time.Duration, remaining int, rps float64, burst int, now time.Time) *inboundRefusal {
	if rps <= 0 {
		return nil
	}
	quarter := (max(burst, 0) + 3) / 4
	recent := p.tokens.count(now)
	if !allowed {
		if recent < quarter {
			t.tokenWants.note(p, now)
		}
		return &inboundRefusal{reason: rejectRPS, retryAfter: retryAfter}
	}
	// Counted even when it is refunded below, so a principal that keeps
	// asking stays heavy.
	p.tokens.add(now)
	if remaining >= quarter || recent < quarter || now.Sub(t.tokenWants.byOther(p)) >= principalWantWindow {
		return nil
	}
	wait := time.Duration(math.Ceil(float64(quarter-remaining)/rps)) * time.Second
	return &inboundRefusal{reason: rejectPrincipalRPS, retryAfter: max(wait, time.Second), remaining: remaining}
}

// acquire takes a slot for s under the reserve rule (mayTake) on the cap its
// backend holds its limit to. t.mu must be held. The backend's TryAcquire
// refuses at that cap itself, so the tenant's slots in use are read only for
// the one case the rule needs more: a heavy principal while a light one wants.
func (t *limitTenant) acquire(s *inboundSlot, now time.Time) (*inboundSlot, *inboundRefusal) {
	eff := s.backend.Limit(s.limit)
	reserve := reserveOf(eff)
	if s.p.held >= reserve && t.lightWanting(s.p, now) {
		if inUse := s.backend.InUse(s.tenantID); inUse >= eff-reserve {
			reason := rejectConcurrency
			if inUse < eff {
				reason = rejectPrincipalConcurrency
			}
			return nil, &inboundRefusal{reason: reason, retryAfter: rateLimitConcurrencyRetryAfter}
		}
	}
	if ok, release := s.backend.TryAcquire(s.tenantID, s.limit); ok {
		s.p.held++
		t.heldNow.Add(1)
		s.release = release
		return s, nil
	}
	if s.p.held < reserve {
		t.slotWants.note(s.p, now)
	}
	return nil, &inboundRefusal{reason: rejectConcurrency, retryAfter: rateLimitConcurrencyRetryAfter}
}

// done gives s's slot back, or its place among the parked, once the request
// has ended. A nil s held nothing.
func (s *inboundSlot) done() {
	if s == nil || s.t == nil {
		return
	}
	t := s.t
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case s.parked:
		s.unpark()
	case s.release != nil:
		s.release()
		s.release = nil
		s.p.held--
		t.heldNow.Add(-1)
		if len(t.waiting) > 0 {
			t.dispatch(t.l.clock())
		}
	}
}

// Park hands the request's slot back while it waits on a fill, unless its
// tenant already has four times its effective concurrency parked or its
// principal twice, when the request is refused, queue_full, and keeps its slot
// until it ends.
func (s *inboundSlot) Park() error {
	if s.t == nil {
		return nil
	}
	t := s.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if s.parked || s.release == nil {
		return nil
	}
	eff := s.backend.Limit(s.limit)
	if t.parked >= 4*eff || s.p.parked >= 2*eff {
		t.l.parkRefusals.Add(1)
		return &inboundRefusal{reason: rejectQueueFull, retryAfter: rateLimitConcurrencyRetryAfter, limit: s.burst, tenant: s.tenantID}
	}
	s.release()
	s.release = nil
	s.p.held--
	t.heldNow.Add(-1)
	s.parked = true
	s.p.parked++
	t.parked++
	t.parkedNow.Add(1)
	t.l.parks.Add(1)
	t.dispatch(t.l.clock())
	return nil
}

// Reacquire takes a slot again for a parked request, waiting under the
// reserve rule while ctx lasts. A request that is not parked has its slot.
func (s *inboundSlot) Reacquire(ctx context.Context) error {
	if s.t == nil {
		return nil
	}
	t := s.t
	t.mu.Lock()
	if !s.parked {
		t.mu.Unlock()
		return nil
	}
	w := &limitWaiter{s: s, ready: make(chan struct{})}
	t.enqueue(w)
	t.dispatch(t.l.clock())
	t.mu.Unlock()

	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !w.granted {
		t.dequeue(w, t.l.clock())
	}
	return ctx.Err()
}

// unpark takes s off the parked. t.mu must be held.
func (s *inboundSlot) unpark() {
	s.parked = false
	s.p.parked--
	s.t.parked--
	s.t.parkedNow.Add(-1)
}

// enqueue adds w to its principal's waiting requests. t.mu must be held.
func (t *limitTenant) enqueue(w *limitWaiter) {
	p := w.s.p
	t.seq++
	w.seq = t.seq
	if len(p.waiters) == 0 {
		p.turn = max(p.turn, t.turn)
		t.waiting = append(t.waiting, p)
	}
	p.waiters = append(p.waiters, w)
}

// dequeue takes w off its principal's waiting requests, a light principal's
// want noted as it stops. t.mu must be held.
func (t *limitTenant) dequeue(w *limitWaiter, now time.Time) {
	p := w.s.p
	if p.light() {
		t.slotWants.note(p, now)
	}
	p.waiters = slices.DeleteFunc(p.waiters, func(x *limitWaiter) bool { return x == w })
	if len(p.waiters) == 0 {
		t.waiting = slices.DeleteFunc(t.waiting, func(x *limitPrincipal) bool { return x == p })
	}
}

// dispatch gives the slots there are to waiting requests. t.mu must be held.
func (t *limitTenant) dispatch(now time.Time) {
	for {
		w := t.next(now)
		if w == nil {
			break
		}
		s := w.s
		ok, release := s.backend.TryAcquire(s.tenantID, s.limit)
		if !ok {
			break
		}
		t.dequeue(w, now)
		t.turn = s.p.turn
		s.p.turn++
		s.release = release
		s.unpark()
		s.p.held++
		t.heldNow.Add(1)
		w.granted = true
		close(w.ready)
		t.l.resumes.Add(1)
	}
	t.retryWhenWantsEnd(now)
}

// retryWhenWantsEnd runs the queue again when the next light principal's want
// ends, while requests wait that it may hold out. t.mu must be held.
func (t *limitTenant) retryWhenWantsEnd(now time.Time) {
	if len(t.waiting) == 0 || t.retry != nil {
		return
	}
	var at time.Time
	for _, wanted := range []time.Time{t.slotWants.prevAt, t.slotWants.lastAt} {
		if end := wanted.Add(principalWantWindow); end.After(now) && (at.IsZero() || end.Before(at)) {
			at = end
		}
	}
	if at.IsZero() {
		return
	}
	t.retry = time.AfterFunc(at.Sub(now), func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.retry = nil
		t.dispatch(t.l.clock())
	})
}

// next is the waiting request to resume next: of the principals whose oldest
// waiting request may take a slot, the one resumed fewest times, the longest
// waiting among equals. t.mu must be held.
func (t *limitTenant) next(now time.Time) *limitWaiter {
	var best *limitWaiter
	for _, p := range t.waiting {
		w := p.waiters[0]
		if best != nil && (p.turn > best.s.p.turn || p.turn == best.s.p.turn && w.seq > best.seq) {
			continue
		}
		s := w.s
		eff := s.backend.Limit(s.limit)
		if t.mayTake(p, s.backend.InUse(s.tenantID), eff, reserveOf(eff), now) {
			best = w
		}
	}
	return best
}

// sweepIfDue starts a sweep, off the caller's path, at most once an interval.
func (l *PrincipalLimits) sweepIfDue(now time.Time) {
	next := l.nextSweep.Load()
	if now.UnixNano() < next || !l.nextSweep.CompareAndSwap(next, now.Add(principalSweepEvery).UnixNano()) {
		return
	}
	go l.sweep(now)
}

// sweep forgets the principals that have held nothing for principalIdle, and
// the tenants left with none.
func (l *PrincipalLimits) sweep(now time.Time) {
	l.tenants.Range(func(id, v any) bool {
		t := v.(*limitTenant)
		t.mu.Lock()
		defer t.mu.Unlock()
		for key, p := range t.principals {
			if p.idle(now) {
				delete(t.principals, key)
			}
		}
		if len(t.principals) == 0 {
			// Under t.mu, so a request that finds t gone looks again only
			// once it has left the map.
			t.gone = true
			l.tenants.CompareAndDelete(id, t)
		}
		return true
	})
}

// idle reports whether p holds, parks and waits for nothing and has not been
// seen for principalIdle.
func (p *limitPrincipal) idle(now time.Time) bool {
	return p.held == 0 && p.parked == 0 && len(p.waiters) == 0 && now.Sub(p.seen) > principalIdle
}
