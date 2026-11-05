package fairqueue

import (
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

const (
	// breakerFailures consecutive Failed outcomes open a host's breaker for
	// breakerWindow; each failed probe doubles the window, up to maxWindow.
	breakerFailures = 5
	breakerWindow   = 30 * time.Second
	// maxWindow bounds a pause or breaker window, so a hostile Retry-After
	// can't park a host for hours.
	maxWindow = 5 * time.Minute
	// defaultBackoff is the first pause without a Retry-After; it doubles per
	// window opened in a row.
	defaultBackoff = 5 * time.Second
	// backoffJitter is the most added on top of a pause, never subtracted, so
	// the upstream's Retry-After is always honoured.
	backoffJitter = 0.2
	// aimdPeriod is how often the adaptive cap may halve, and how long a host
	// must run at its cap without loss to gain a slot back.
	aimdPeriod = 10 * time.Second
	// mOne is a multiplier of 1 in the adaptive cap's fixed point; the cap
	// never falls below a sixteenth of the configured one.
	mOne   = 1 << 20
	mFloor = mOne / 16
)

// HostTable is the state of each upstream host that every dispatcher sharing
// it obeys: the pauses a 429 or 503 opens, per host and caller; the circuit
// breaker; and the adaptive cap's multiplier. What a dispatcher's pick reads
// is atomic, so it never takes the table's lock under its own; a change is
// made under the table's lock and then announced to each dispatcher, which
// takes its own lock alone. Safe for concurrent use.
type HostTable struct {
	clock  eventclock.Clock
	jitter func() float64
	opened func(Pause)

	mu          sync.Mutex
	hosts       map[string]*hostState
	sweepAt     int
	dispatchers []*Dispatcher

	probeSeq atomic.Uint64
	paused   atomic.Int64
	open     atomic.Int64
	halfOpen atomic.Int64
	cuts     atomic.Int64
}

// HostStats counts the hosts in each state, and the times a host's adaptive
// cap was halved, read without a lock.
type HostStats struct {
	Paused, Open, HalfOpen int64
	AIMDReductions         int64
}

// Pause is a window a throttled outcome opened for one caller on a host,
// until Until, capped at the longest a window may run. Level is its place in
// the caller's escalation: 1 for the first window in a row.
type Pause struct {
	Host, Caller string
	Status       int
	Until        time.Time
	Level        int
}

// OnPause calls fn, outside the table's lock, each time a throttled outcome
// opens a caller's pause on a host: not when one already open grows, nor for
// one SetPause opens. It is set before the table is used.
func (t *HostTable) OnPause(fn func(Pause)) { t.opened = fn }

// minSweep is the size the host table grows to before idle hosts are
// forgotten.
const minSweep = 1024

// NewHostTable returns a table with every host closed and at its full cap,
// timing windows on clock.
func NewHostTable(clock eventclock.Clock) *HostTable {
	return &HostTable{
		clock:   clock,
		jitter:  rand.Float64, //nolint:gosec // jitter, not security
		hosts:   make(map[string]*hostState),
		sweepAt: minSweep,
	}
}

type breakerPhase uint8

const (
	phaseClosed breakerPhase = iota
	phaseOpen
	phaseHalfOpen
)

type hostState struct {
	key  string
	refs atomic.Int32

	// Read by picks.
	openUntil atomic.Int64  // unix ns the breaker opens until; 0 when closed
	probe     atomic.Uint64 // the half-open probe in flight; 0 when free
	m         atomic.Int64  // the adaptive cap's multiplier, of mOne
	pRef      atomic.Int64  // the largest configured cap a dispatcher reported
	atCap     atomic.Bool   // a dispatcher ran at its cap this period
	capped    atomic.Int32  // dispatchers at their cap now
	pauses    atomic.Pointer[map[string]pauseWindow]

	// Under HostTable.mu.
	phase        breakerPhase
	fails        int
	window       time.Duration
	breakerGen   uint64
	breakerTimer eventclock.Timer
	recs         map[string]*pauseRec
	nPaused      int
	periodStart  time.Time
	lastCut      time.Time
	loss         bool
	// held is the multiplier the cap last ran at for a period without loss,
	// which a cut cap doubles back up to; climbing is set while it does.
	held     int64
	climbing bool
}

type pauseWindow struct {
	until  int64 // unix ns
	status int
}

type pauseRec struct {
	until  time.Time
	status int
	fails  int
	active bool
	timer  eventclock.Timer
}

// ref returns host's state, counted as referenced until unref.
func (t *HostTable) ref(host string) *hostState {
	t.mu.Lock()
	defer t.mu.Unlock()
	hs := t.entryLocked(host)
	hs.refs.Add(1)
	return hs
}

func (hs *hostState) unref() { hs.refs.Add(-1) }

func (t *HostTable) entryLocked(host string) *hostState {
	if hs := t.hosts[host]; hs != nil {
		return hs
	}
	if len(t.hosts) >= t.sweepAt {
		t.sweepLocked()
	}
	hs := &hostState{key: host, held: mOne}
	hs.m.Store(mOne)
	t.hosts[host] = hs
	return hs
}

// sweepLocked forgets hosts nobody references whose state is the default.
func (t *HostTable) sweepLocked() {
	now := t.clock.Now()
	for key, hs := range t.hosts {
		for caller, r := range hs.recs {
			if !r.active && now.After(r.until.Add(maxWindow)) {
				delete(hs.recs, caller)
			}
		}
		if hs.refs.Load() == 0 && hs.phase == phaseClosed && hs.fails == 0 && len(hs.recs) == 0 && hs.m.Load() == mOne {
			delete(t.hosts, key)
		}
	}
	t.sweepAt = max(minSweep, 2*len(t.hosts))
}

func (t *HostTable) register(d *Dispatcher) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dispatchers = append(t.dispatchers, d)
}

// notify tells each dispatcher host's state changed. The table's lock is not
// held.
func (t *HostTable) notify(host string) {
	t.mu.Lock()
	ds := t.dispatchers
	t.mu.Unlock()
	for _, d := range ds {
		d.hostChanged(host)
	}
}

// Stats reads the host-state gauges.
func (t *HostTable) Stats() HostStats {
	return HostStats{Paused: t.paused.Load(), Open: t.open.Load(), HalfOpen: t.halfOpen.Load(), AIMDReductions: t.cuts.Load()}
}

// Refusal is what host's state answers a call to it as caller that takes no
// dispatcher's slot: a *Busy while caller is paused there, for a pausable
// call, or the breaker is open or half-open, since such a call is never the
// probe; else nil.
func (t *HostTable) Refusal(host, caller string, pausable bool) error {
	t.mu.Lock()
	hs := t.hosts[host]
	t.mu.Unlock()
	if hs == nil {
		return nil
	}
	now := t.clock.Now()
	if hs.halfOpenAt(now.UnixNano()) {
		return &Busy{Reason: ReasonUpstreamUnavailable, RetryAfter: time.Second}
	}
	return hostRefusal(hs, caller, pausable, now)
}

// openAt reports whether the breaker refuses everything at now.
func (hs *hostState) openAt(now int64) bool {
	u := hs.openUntil.Load()
	return u != 0 && now < u
}

// halfOpenAt reports whether the breaker's window has passed, so one probe
// may go.
func (hs *hostState) halfOpenAt(now int64) bool {
	u := hs.openUntil.Load()
	return u != 0 && now >= u
}

// pausedFor returns caller's pause on the host at now.
func (hs *hostState) pausedFor(caller string, now int64) (pauseWindow, bool) {
	p := hs.pauses.Load()
	if p == nil {
		return pauseWindow{}, false
	}
	w, ok := (*p)[caller]
	return w, ok && now < w.until
}

// effective is the adaptive cap for a configured cap of pCfg: never under 1.
func (hs *hostState) effective(pCfg int) int {
	if pCfg <= 0 {
		return 0
	}
	hs.reportCap(pCfg)
	return max(1, int(int64(pCfg)*hs.m.Load()/mOne))
}

func (hs *hostState) reportCap(pCfg int) {
	for {
		cur := hs.pRef.Load()
		if int64(pCfg) <= cur || hs.pRef.CompareAndSwap(cur, int64(pCfg)) {
			return
		}
	}
}

// Observe reports how one call to host, made as caller, ended. A Throttled
// outcome that is Pausable pauses host for caller; Failed outcomes in a row
// open the breaker; a 503 or a response-header timeout halves the adaptive
// cap. Every dispatcher on the table is then told, if anything changed.
func (t *HostTable) Observe(host, caller string, o Outcome) {
	now := t.clock.Now()
	t.mu.Lock()
	hs := t.entryLocked(host)
	t.advanceLocked(hs, now)
	changed := false
	var opened *Pause
	switch o.Kind {
	case OK:
		hs.fails = 0
		if hs.phase != phaseClosed {
			t.closeLocked(hs)
			changed = true
		}
		if r := hs.recs[caller]; r != nil && !r.active {
			delete(hs.recs, caller)
		}
	case Failed:
		switch hs.phase {
		case phaseHalfOpen:
			t.openLocked(hs, now, min(2*hs.window, maxWindow))
			changed = true
		case phaseClosed:
			if hs.fails++; hs.fails >= breakerFailures {
				t.openLocked(hs, now, breakerWindow)
				changed = true
			}
		}
	case Throttled:
		if o.Pausable {
			var grew bool
			if grew, opened = t.throttleLocked(hs, caller, o.Status, o.RetryAfter, now); grew {
				changed = true
			}
		}
	}
	if hs.phase == phaseHalfOpen && hs.probe.Swap(0) != 0 {
		changed = true
	}
	if t.aimdLocked(hs, o, now) {
		changed = true
	}
	t.mu.Unlock()
	if changed {
		t.notify(host)
	}
	if opened != nil && t.opened != nil {
		t.opened(*opened)
	}
}

// SetPause opens caller's pause on host until until, as another replica
// reported it: capped at maxWindow from now, kept if a longer one is open,
// and not jittered again. The caller's escalation takes level when it is
// higher, without a step of its own, so the next window opened here is one
// level up; a level of 0 leaves it as it is.
func (t *HostTable) SetPause(host, caller string, status int, until time.Time, level int) {
	now := t.clock.Now()
	until = minTime(until, now.Add(maxWindow))
	if !until.After(now) {
		return
	}
	t.mu.Lock()
	hs := t.entryLocked(host)
	r := t.recLocked(hs, caller)
	r.fails = max(r.fails, level)
	changed := false
	if !r.active || until.After(r.until) {
		t.pauseLocked(hs, r, status, until, now)
		changed = true
	}
	t.mu.Unlock()
	if changed {
		t.notify(host)
	}
}

// advanceLocked moves an open breaker whose window has passed to half-open,
// in case its timer has yet to run.
func (t *HostTable) advanceLocked(hs *hostState, now time.Time) {
	if hs.phase == phaseOpen && hs.halfOpenAt(now.UnixNano()) {
		hs.phase = phaseHalfOpen
		t.open.Add(-1)
		t.halfOpen.Add(1)
	}
}

func (t *HostTable) openLocked(hs *hostState, now time.Time, window time.Duration) {
	switch hs.phase {
	case phaseClosed:
		t.open.Add(1)
	case phaseHalfOpen:
		t.halfOpen.Add(-1)
		t.open.Add(1)
	}
	hs.phase = phaseOpen
	hs.window = window
	hs.openUntil.Store(now.Add(window).UnixNano())
	hs.probe.Store(0)
	hs.breakerGen++
	gen := hs.breakerGen
	if hs.breakerTimer != nil {
		hs.breakerTimer.Stop()
	}
	hs.breakerTimer = t.clock.AfterFunc(window, func() { t.windowEnded(hs, gen) })
}

func (t *HostTable) closeLocked(hs *hostState) {
	switch hs.phase {
	case phaseOpen:
		t.open.Add(-1)
	case phaseHalfOpen:
		t.halfOpen.Add(-1)
	}
	hs.phase = phaseClosed
	hs.fails, hs.window = 0, 0
	hs.openUntil.Store(0)
	hs.probe.Store(0)
	hs.breakerGen++
	if hs.breakerTimer != nil {
		hs.breakerTimer.Stop()
		hs.breakerTimer = nil
	}
}

// windowEnded lets a probe go once the breaker's window has passed.
func (t *HostTable) windowEnded(hs *hostState, gen uint64) {
	t.mu.Lock()
	moved := hs.breakerGen == gen && hs.phase == phaseOpen
	if moved {
		hs.phase = phaseHalfOpen
		t.open.Add(-1)
		t.halfOpen.Add(1)
	}
	t.mu.Unlock()
	if moved {
		t.notify(hs.key)
	}
}

// probeEnded frees the probe flag a slot held, when no outcome was reported
// for it, and reports whether it did.
func (hs *hostState) probeEnded(token uint64) bool {
	return token != 0 && hs.probe.CompareAndSwap(token, 0)
}

func (t *HostTable) recLocked(hs *hostState, caller string) *pauseRec {
	r := hs.recs[caller]
	if r == nil {
		if hs.recs == nil {
			hs.recs = make(map[string]*pauseRec)
		}
		r = &pauseRec{}
		hs.recs[caller] = r
	}
	return r
}

// throttleLocked opens caller's pause from a throttled outcome, and reports
// whether the window opened or grew, and the window when it opened. The
// schedule escalates once per window: a throttle inside an open window only
// extends it to a longer Retry-After.
func (t *HostTable) throttleLocked(hs *hostState, caller string, status int, retryAfter time.Duration, now time.Time) (bool, *Pause) {
	r := t.recLocked(hs, caller)
	if r.active {
		if retryAfter <= 0 {
			return false, nil
		}
		until := now.Add(min(retryAfter, maxWindow))
		if !until.After(r.until) {
			return false, nil
		}
		t.pauseLocked(hs, r, status, until, now)
		return true, nil
	}
	if now.After(r.until.Add(maxWindow)) {
		r.fails = 0 // long enough since the last window to start over
	}
	r.fails++
	until := now.Add(t.backoffWindow(retryAfter, r.fails))
	t.pauseLocked(hs, r, status, until, now)
	return true, &Pause{Host: hs.key, Caller: caller, Status: status, Until: minTime(until, now.Add(maxWindow)), Level: r.fails}
}

// backoffWindow is retryAfter when given, else defaultBackoff doubled per
// window before this one, capped at maxWindow, then jittered upward.
func (t *HostTable) backoffWindow(retryAfter time.Duration, fails int) time.Duration {
	d := retryAfter
	if d <= 0 {
		d = defaultBackoff << min(max(fails-1, 0), 6)
	}
	d = min(d, maxWindow)
	return d + time.Duration(t.jitter()*backoffJitter*float64(d))
}

func (t *HostTable) pauseLocked(hs *hostState, r *pauseRec, status int, until, now time.Time) {
	if !r.active {
		r.active = true
		if hs.nPaused++; hs.nPaused == 1 {
			t.paused.Add(1)
		}
	}
	r.until, r.status = until, status
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = t.clock.AfterFunc(until.Sub(now), func() { t.pauseEnded(hs, r) })
	t.publishLocked(hs)
}

func (t *HostTable) pauseEnded(hs *hostState, r *pauseRec) {
	t.mu.Lock()
	ended := r.active && !t.clock.Now().Before(r.until)
	if ended {
		r.active = false
		if hs.nPaused--; hs.nPaused == 0 {
			t.paused.Add(-1)
		}
		t.publishLocked(hs)
	}
	t.mu.Unlock()
	if ended {
		t.notify(hs.key)
	}
}

// publishLocked replaces the pauses picks read with the open ones.
func (t *HostTable) publishLocked(hs *hostState) {
	if hs.nPaused == 0 {
		hs.pauses.Store(nil)
		return
	}
	m := make(map[string]pauseWindow, hs.nPaused)
	for caller, r := range hs.recs {
		if r.active {
			m[caller] = pauseWindow{until: r.until.UnixNano(), status: r.status}
		}
	}
	hs.pauses.Store(&m)
}

// aimdLocked applies o to the adaptive cap and reports whether it changed:
// a loss halves it at most once per period. A period at the cap without loss
// doubles it back towards the last cap that held, then adds one slot of the
// largest configured cap. A loss while doubling makes the cap it falls to the
// one that held, so a host that can no longer take its old cap is not driven
// back to it.
func (t *HostTable) aimdLocked(hs *hostState, o Outcome, now time.Time) bool {
	changed := false
	if hs.periodStart.IsZero() {
		hs.periodStart = now
	}
	if now.Sub(hs.periodStart) >= aimdPeriod {
		atCap := hs.atCap.Swap(false) || hs.capped.Load() > 0
		if m := hs.m.Load(); !hs.loss && atCap && m < mOne {
			if m < hs.held {
				hs.m.Store(min(hs.held, 2*m))
				hs.climbing = true
			} else {
				step := (mOne + max(hs.pRef.Load(), 1) - 1) / max(hs.pRef.Load(), 1)
				hs.m.Store(min(mOne, m+step))
				hs.held, hs.climbing = hs.m.Load(), false
			}
			changed = true
		}
		hs.periodStart, hs.loss = now, false
	}
	if o.Status == 503 || (o.Kind == Failed && o.Timeout) {
		hs.loss = true
		if hs.lastCut.IsZero() || now.Sub(hs.lastCut) >= aimdPeriod {
			hs.lastCut = now
			if m := hs.m.Load(); m > mFloor {
				hs.m.Store(max(mFloor, m/2))
				t.cuts.Add(1)
				changed = true
			}
			if hs.climbing {
				hs.held, hs.climbing = hs.m.Load(), false
			}
		}
	}
	return changed
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
