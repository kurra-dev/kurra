package api

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/shardmap"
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
)

// PrincipalLimits keeps, per tenant, what each principal holds of the
// tenant's inbound concurrency on this replica, and how many of the tenant's
// request tokens it took lately. Build one per process with
// NewPrincipalLimits and share it between every route; with none, a tenant's
// limits are not shared out.
type PrincipalLimits struct {
	tenants   *shardmap.Map[*limitTenant]
	nextSweep atomic.Int64 // unix nanoseconds
	// now is the clock; nil is time.Now.
	now func() time.Time
}

// NewPrincipalLimits returns a PrincipalLimits that has seen no request.
func NewPrincipalLimits() *PrincipalLimits {
	return &PrincipalLimits{tenants: shardmap.New[*limitTenant](shardmap.DefaultShards)}
}

func (l *PrincipalLimits) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// limitTenant is one tenant's principals.
type limitTenant struct {
	mu sync.Mutex
	// gone is set once a sweep has dropped the tenant; a request that finds
	// it looks the tenant up again.
	gone       bool
	principals map[string]*limitPrincipal
	// lightWanted is when a principal holding fewer than the reserve was
	// last refused a slot.
	lightWanted time.Time
	// lightRefused is when a principal that took fewer than a quarter of the
	// burst in the window was last refused a token.
	lightRefused time.Time
}

// limitPrincipal is what one principal of a tenant holds, and the tokens it
// took lately.
type limitPrincipal struct {
	held   int
	tokens tokenWindow
	seen   time.Time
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
	remaining  int
}

func (e *inboundRefusal) Error() string { return "api: refused by the inbound limits: " + e.reason }

// inboundSlot is a request's place in its tenant's inbound concurrency.
type inboundSlot struct {
	t       *limitTenant
	p       *limitPrincipal
	release func() // the backend's, while a slot is held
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
	return !t.lightWanting(now)
}

// lightWanting reports whether a light principal wanted a slot within
// principalWantWindow. t.mu must be held.
func (t *limitTenant) lightWanting(now time.Time) bool {
	return now.Sub(t.lightWanted) < principalWantWindow
}

// lock returns tenantID's state, locked, and principal's within it.
func (l *PrincipalLimits) lock(tenantID, principal string, now time.Time) (*limitTenant, *limitPrincipal) {
	var t *limitTenant
	for {
		var ok bool
		if t, ok = l.tenants.Load(tenantID); !ok {
			var loaded bool
			t, loaded = l.tenants.LoadOrStore(tenantID, &limitTenant{principals: map[string]*limitPrincipal{}})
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
// concurrency of 0 or less, is that limit off.
func (l *PrincipalLimits) admit(tenantID, principal string, tokens ratelimit.Limiter, slots ratelimit.Concurrency, rps float64, burst, limit int) (*inboundSlot, *inboundRefusal) {
	allowed, retryAfter, remaining := tokens.Allow(tenantID, rps, float64(burst))
	if rps <= 0 && limit <= 0 {
		return &inboundSlot{}, nil
	}
	now := l.clock()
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
		return &inboundSlot{}, nil
	}
	return t.acquire(tenantID, p, slots, limit, now)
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
			t.lightRefused = now
		}
		return &inboundRefusal{reason: rejectRPS, retryAfter: retryAfter}
	}
	// Counted even when it is refunded below, so a principal that keeps
	// asking stays heavy.
	p.tokens.add(now)
	if remaining >= quarter || recent < quarter || now.Sub(t.lightRefused) >= principalWantWindow {
		return nil
	}
	wait := time.Duration(math.Ceil(float64(quarter-remaining)/rps)) * time.Second
	return &inboundRefusal{reason: rejectPrincipalRPS, retryAfter: max(wait, time.Second), remaining: remaining}
}

// acquire takes one of the tenant's slots for p from backend, under the
// reserve rule on the cap backend holds limit to. t.mu must be held.
func (t *limitTenant) acquire(tenantID string, p *limitPrincipal, backend ratelimit.Concurrency, limit int, now time.Time) (*inboundSlot, *inboundRefusal) {
	eff := backend.Limit(limit)
	reserve := reserveOf(eff)
	inUse := backend.InUse(tenantID)
	if t.mayTake(p, inUse, eff, reserve, now) {
		if ok, release := backend.TryAcquire(tenantID, limit); ok {
			p.held++
			return &inboundSlot{t: t, p: p, release: release}, nil
		}
		inUse = eff
	}
	if p.held < reserve {
		t.lightWanted = now
	}
	reason := rejectConcurrency
	if inUse < eff {
		reason = rejectPrincipalConcurrency
	}
	return nil, &inboundRefusal{reason: reason, retryAfter: rateLimitConcurrencyRetryAfter}
}

// done gives s's slot back, once the request has ended.
func (s *inboundSlot) done() {
	if s.t == nil {
		return
	}
	s.t.mu.Lock()
	defer s.t.mu.Unlock()
	if s.release != nil {
		s.release()
		s.release = nil
		s.p.held--
	}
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
	l.tenants.DeleteFunc(func(_ string, t *limitTenant) bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		for key, p := range t.principals {
			if p.idle(now) {
				delete(t.principals, key)
			}
		}
		if len(t.principals) > 0 {
			return false
		}
		t.gone = true
		return true
	})
}

// idle reports whether p holds nothing and has not been seen for
// principalIdle.
func (p *limitPrincipal) idle(now time.Time) bool {
	return p.held == 0 && now.Sub(p.seen) > principalIdle
}
