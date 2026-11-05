// Package fairqueue hands out upstream fetch slots fairly. Requests queue per
// tenant, then per principal, then per (mirror, host), and each free slot
// goes to the tenant holding the fewest, with recent slot-seconds breaking
// ties. Light tenants keep a reserve of every host and of the replica that
// established tenants can't take, and no tenant holds more than half of
// either while there are two or more. A table of per-host state shared by
// dispatchers pauses a caller the upstream throttles, cuts a host off with a
// circuit breaker, and shrinks the host's cap on loss.
//
// Waits, windows and periods are timed on an injected eventclock.Clock.
package fairqueue

import (
	"context"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

// Request is one call for an upstream slot.
type Request struct {
	// Tenant, Principal and Mirror are the flows the call queues in; Host is
	// the upstream's canonical key.
	Tenant, Principal, Mirror, Host string
	// Caller is what the upstream sees: a credential id, or "" for the
	// anonymous egress. Pauses are per host and caller.
	Caller string
	// Unpaused is set for a call that does not honour throttling: no pause
	// holds it back, as none of its outcomes opens one.
	Unpaused bool
	// Waiters is how many clients wait on the call's result; nil counts as
	// one. A call nobody waits on any more defers to other tenants' calls.
	Waiters *atomic.Int32
}

// OutcomeKind is how an upstream call ended, for the host's state.
type OutcomeKind uint8

const (
	// OK is a call the upstream served, including a 4xx other than 429.
	OK OutcomeKind = iota
	// Throttled is a 429 or 503.
	Throttled
	// Failed is a connect or response-header failure, a stalled body or
	// another 5xx.
	Failed
)

// Outcome is how one upstream call ended.
type Outcome struct {
	Kind OutcomeKind
	// Status is the HTTP status, 0 for a transport failure. A 503 shrinks the
	// host's cap; a 429 doesn't.
	Status int
	// Pausable is set when the call honours throttling, so a 429 or 503 may
	// pause the host for its caller.
	Pausable bool
	// RetryAfter is the upstream's, for Throttled.
	RetryAfter time.Duration
	// Timeout marks a Failed call that timed out waiting for response
	// headers, which shrinks the host's cap as a 503 does.
	Timeout bool
}

// Reason says why a request was refused.
type Reason string

const (
	ReasonWaitEstimate        Reason = "wait_estimate"
	ReasonQueueWait           Reason = "queue_wait"
	ReasonTenantQueueFull     Reason = "tenant_queue_full"
	ReasonHostQueueFull       Reason = "host_queue_full"
	ReasonQueueFull           Reason = "queue_full"
	ReasonEvicted             Reason = "evicted"
	ReasonUpstreamBackoff     Reason = "upstream_backoff"
	ReasonUpstreamUnavailable Reason = "upstream_unavailable"
)

// Busy is a refusal. RetryAfter is the base, unjittered delay before the
// client should try again.
type Busy struct {
	Reason     Reason
	RetryAfter time.Duration
	// Status is, for ReasonUpstreamBackoff, the status that opened the pause.
	Status int
}

func (b *Busy) Error() string {
	return fmt.Sprintf("fairqueue: refused (%s), retry in %s", b.Reason, b.RetryAfter.Round(time.Millisecond))
}

// HostLimit overrides the per-replica cap of one host. ClusterMaxInflight,
// when set, is divided between the live replicas instead.
type HostLimit struct {
	MaxInflight        int
	ClusterMaxInflight int
}

// Config sets a dispatcher's caps.
type Config struct {
	// PerHost is the cap per host, P; 0 sets no cap, reserve or ceiling per
	// host.
	PerHost int
	// Total is the cap across hosts, C; 0 sets no cap, reserve or ceiling
	// across hosts.
	Total int
	// QueueWait is how long a request waits for a slot before it is refused;
	// 0 refuses at once whatever can't start.
	QueueWait time.Duration
	// Limits overrides PerHost by canonical host. It is read, never written.
	Limits map[string]HostLimit
	// Hosts is the per-host state table, shared with other dispatchers; nil
	// gives the dispatcher one of its own.
	Hosts *HostTable
	// LockWait, when set, is called with how long each wait for the
	// dispatcher's lock took, on the real clock. It runs under the lock, so
	// it must be quick, such as recording into a histogram.
	LockWait func(time.Duration)
	// Lane keeps LaneOf(P) of each host's configured cap P out of the
	// dispatcher, for a lane of its own beside it, so the two together
	// never pass P.
	Lane bool
}

// LaneOf is the lane kept out of a configured cap of p: an eighth, at least
// one, and none below a cap of two, which has no room for both.
func LaneOf(p int) int {
	if p < 2 {
		return 0
	}
	return max(1, p/8)
}

// Stats is the dispatcher's gauges and counters, read without its lock.
type Stats struct {
	// Waiting, Executing and ActiveTenants are gauges: the requests queued and
	// holding slots, and the tenants doing either.
	Waiting, Executing, ActiveTenants int64
	// HostSkips counts hosts with requests waiting that a pick passed over,
	// cut off or full; TotalBinding the starts made while the replica total
	// bound; ReserveStarts the starts a reserve let through; ReserveFull the
	// picks a reserve held a host's or the replica's top back; CeilingHolds
	// the times a tenant with requests waiting reached a ceiling; and
	// OrphanDeferrals the requests nobody waits on that stood aside.
	HostSkips, TotalBinding, ReserveStarts, ReserveFull, CeilingHolds, OrphanDeferrals int64
}

// TenantStats is one tenant's part of Stats.
type TenantStats struct {
	Waiting, Executing                           int64
	ReserveStarts, CeilingHolds, OrphanDeferrals int64
}

const (
	// tau is the time constant of recent service: a 60 s half-life.
	tau = 60 / math.Ln2
	// lightService is the recent service, in slot-seconds, under which a
	// tenant holding nothing in a scope is light there.
	lightService = 5.0
	// forgetService is the recent service under which an idle record goes.
	forgetService = 0.01
	// rebaseEvery is how often recent service is rebased onto a new epoch.
	rebaseEvery = time.Hour
	// maxRetryAfter bounds a queueing refusal's Retry-After.
	maxRetryAfter = 60 * time.Second
)

// Dispatcher hands out the slots of one budget, such as artifact or metadata
// calls. Safe for concurrent use.
type Dispatcher struct {
	clock   eventclock.Clock
	counter eventclock.Counter
	table   *HostTable
	cfg     Config

	replicas atomic.Int32

	mu         sync.Mutex
	tenants    map[string]*tenant
	hosts      map[string]*hostQ
	scan       []*hostQ // hosts with a tenant in their heaps
	orphaned   []*hostQ // hosts with orphans
	inUse      int
	queued     int
	startable  int
	reservesOn bool
	epoch      time.Time
	now        time.Time
	nowNs      int64
	g          float64 // e^((now-epoch)/tau)
	seq        uint64
	served     uint64
	runGen     uint64

	active int // tenants holding or queueing

	waitingG, executingG, activeG atomic.Int64
	hostSkips, totalBinding       atomic.Int64
	reserveStarts, reserveFull    atomic.Int64
	ceilingHolds, orphanDefers    atomic.Int64
	// tenantStats maps every tenant the dispatcher has seen to its
	// *tenantCounters, kept after the tenant's record goes so its counters
	// never restart.
	tenantStats sync.Map

	// onStart, when set by a test, sees each request as it starts; deferRuns
	// lets a test queue a batch before any of it is dispatched.
	onStart   func(*entry)
	deferRuns bool
}

// New returns a dispatcher with nothing queued or held.
func New(clock eventclock.Clock, cfg Config) *Dispatcher {
	counter, ok := clock.(eventclock.Counter)
	if !ok {
		counter = eventclock.Real{}
	}
	if cfg.Hosts == nil {
		cfg.Hosts = NewHostTable(clock)
	}
	cfg.QueueWait = max(cfg.QueueWait, 0)
	d := &Dispatcher{
		clock:   clock,
		counter: counter,
		table:   cfg.Hosts,
		cfg:     cfg,
		tenants: make(map[string]*tenant),
		hosts:   make(map[string]*hostQ),
		epoch:   clock.Now(),
		g:       1,
	}
	d.replicas.Store(1)
	cfg.Hosts.register(d)
	return d
}

// Stats reads the gauges and counters.
func (d *Dispatcher) Stats() Stats {
	return Stats{
		Waiting: d.waitingG.Load(), Executing: d.executingG.Load(), ActiveTenants: d.activeG.Load(),
		HostSkips: d.hostSkips.Load(), TotalBinding: d.totalBinding.Load(),
		ReserveStarts: d.reserveStarts.Load(), ReserveFull: d.reserveFull.Load(),
		CeilingHolds: d.ceilingHolds.Load(), OrphanDeferrals: d.orphanDefers.Load(),
	}
}

// EachTenant calls fn with each tenant the dispatcher has seen and its stats,
// read without the dispatcher's lock.
func (d *Dispatcher) EachTenant(fn func(tenant string, s TenantStats)) {
	d.tenantStats.Range(func(k, v any) bool {
		c := v.(*tenantCounters)
		fn(k.(string), TenantStats{
			Waiting: c.waiting.Load(), Executing: c.executing.Load(),
			ReserveStarts: c.reserveStarts.Load(), CeilingHolds: c.ceilingHolds.Load(), OrphanDeferrals: c.orphanDefers.Load(),
		})
		return true
	})
}

func (d *Dispatcher) lock() {
	if d.cfg.LockWait == nil {
		d.mu.Lock()
		return
	}
	start := time.Now()
	d.mu.Lock()
	d.cfg.LockWait(time.Since(start))
}

func (d *Dispatcher) unlock() {
	d.waitingG.Store(int64(d.queued))
	d.executingG.Store(int64(d.inUse))
	d.activeG.Store(int64(d.active))
	d.mu.Unlock()
}

func noRelease() {}

// Acquire waits, until ctx ends or the queue wait passes on the
// dispatcher's clock, for the slot fair queuing gives req, and returns its
// release, which is never nil and does nothing after its first call. A
// refusal is a *Busy; when ctx ends first, its error is returned. Either way
// nothing is held.
func (d *Dispatcher) Acquire(ctx context.Context, req Request) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return noRelease, err
	}
	hs := d.table.ref(req.Host)
	if d.cfg.Total <= 0 && d.configuredCap(req.Host) == 0 {
		err := hostRefusal(hs, req.Caller, !req.Unpaused, d.clock.Now())
		hs.unref()
		if err != nil {
			return noRelease, err
		}
		return noRelease, nil
	}
	d.lock()
	d.tickLocked()
	e, err := d.submitLocked(req, hs)
	if err != nil {
		d.unlock()
		return noRelease, err
	}
	switch {
	case e.state == stateGranted:
		d.unlock()
		return e.release, nil
	case e.state == stateRefused:
		d.unlock()
		return noRelease, e.err
	case d.cfg.QueueWait == 0:
		err := d.busyLocked(ReasonQueueWait, e.th, e.th.waiting)
		d.removeLocked(e)
		d.settleLocked(e, stateRefused, err)
		d.runLocked()
		d.unlock()
		return noRelease, err
	}
	e.ready = make(chan struct{})
	e.timer = d.clock.AfterFunc(d.cfg.QueueWait, func() { d.expire(e) })
	d.unlock()
	stop := context.AfterFunc(ctx, func() { d.cancel(e) })
	d.counter.Add(-1)
	<-e.ready
	stop()
	e.timer.Stop()
	switch e.state {
	case stateGranted, stateReleased:
		if err := ctx.Err(); err != nil {
			// Handed a slot as ctx ended: give it straight back.
			e.release()
			return noRelease, err
		}
		return e.release, nil
	case stateCancelled:
		return noRelease, ctx.Err()
	}
	return noRelease, e.err
}

// hostRefusal is the refusal host's state gives caller at now, if any; a
// call that is not pausable is held back only by the breaker.
func hostRefusal(hs *hostState, caller string, pausable bool, now time.Time) error {
	ns := now.UnixNano()
	if hs.openAt(ns) {
		return &Busy{Reason: ReasonUpstreamUnavailable, RetryAfter: time.Duration(hs.openUntil.Load() - ns)}
	}
	if !pausable {
		return nil
	}
	if w, ok := hs.pausedFor(caller, ns); ok {
		return &Busy{Reason: ReasonUpstreamBackoff, RetryAfter: time.Duration(w.until - ns), Status: w.status}
	}
	return nil
}

// release gives e's slot back; calls after the first do nothing.
func (e *entry) release() {
	if !e.released.CompareAndSwap(false, true) {
		return
	}
	d := e.d
	d.lock()
	d.tickLocked()
	probeFreed := d.finishLocked(e)
	d.runLocked()
	host := e.th.host
	d.unlock()
	if probeFreed {
		d.table.notify(host)
	}
}

// expire refuses e once its queue wait has passed.
func (d *Dispatcher) expire(e *entry) {
	d.lock()
	if e.waiting() {
		d.tickLocked()
		err := d.busyLocked(ReasonQueueWait, e.th, e.th.waiting)
		d.removeLocked(e)
		d.settleLocked(e, stateRefused, err)
		d.runLocked()
	}
	d.unlock()
}

// cancel withdraws e once its context has ended.
func (d *Dispatcher) cancel(e *entry) {
	d.lock()
	if e.waiting() {
		d.tickLocked()
		d.removeLocked(e)
		d.settleLocked(e, stateCancelled, nil)
		d.runLocked()
	}
	d.unlock()
}

// Observe reports how one upstream call to host, made as caller, ended. It
// drives the pause, per host and caller, and the breaker and adaptive cap,
// per host, of every dispatcher sharing the host table.
func (d *Dispatcher) Observe(host, caller string, o Outcome) {
	d.table.Observe(host, caller, o)
}

// SetTenantCount is the count of live tenants in the deployment. Two or more
// turn the reserves and ceilings on; one turns them off.
func (d *Dispatcher) SetTenantCount(n int) {
	d.lock()
	defer d.unlock()
	d.tickLocked()
	switch {
	case n >= 2 && !d.reservesOn:
		d.setReservesLocked(true)
	case n == 1 && d.reservesOn:
		d.setReservesLocked(false)
	default:
		return
	}
	d.runLocked()
}

// SetReplicas is the count of live replicas sharing cluster-wide host caps;
// 1 without a shared count.
func (d *Dispatcher) SetReplicas(n int) {
	d.replicas.Store(int32(min(max(n, 1), math.MaxInt32))) //nolint:gosec // clamped to the int32 range
	d.lock()
	defer d.unlock()
	d.tickLocked()
	for _, hq := range d.hosts {
		d.refreshCapLocked(hq)
	}
	d.runLocked()
}

// configuredCap is host's cap before adaptation, P_cfg, less the lane when
// the dispatcher keeps one out.
func (d *Dispatcher) configuredCap(host string) int {
	p := d.ConfiguredCap(host)
	if d.cfg.Lane {
		p -= LaneOf(p)
	}
	return p
}

// ConfiguredCap is host's cap before adaptation and before any lane: its
// cluster-wide cap divided between the replicas, else its own cap, else the
// default; 0 is no cap.
func (d *Dispatcher) ConfiguredCap(host string) int {
	if lim, ok := d.cfg.Limits[host]; ok {
		if lim.ClusterMaxInflight > 0 {
			r := int(d.replicas.Load())
			return max(1, (lim.ClusterMaxInflight+r-1)/r)
		}
		if lim.MaxInflight > 0 {
			return lim.MaxInflight
		}
	}
	return max(d.cfg.PerHost, 0)
}

// hostChanged applies a change in host's shared state: a new cap, a pause
// or an open breaker, which refuses what waits there, or a window's end.
func (d *Dispatcher) hostChanged(host string) {
	d.lock()
	defer d.unlock()
	hq := d.hosts[host]
	if hq == nil {
		return
	}
	d.tickLocked()
	d.refreshCapLocked(hq)
	d.refuseHostLocked(hq)
	d.runLocked()
}

// tickLocked reads the clock, rebasing recent service onto a new epoch once
// the old one is rebaseEvery behind.
func (d *Dispatcher) tickLocked() {
	now := d.clock.Now()
	d.now, d.nowNs = now, now.UnixNano()
	if el := now.Sub(d.epoch); el >= rebaseEvery {
		d.rebaseLocked(now, math.Exp(-el.Seconds()/tau))
	}
	d.g = math.Exp(now.Sub(d.epoch).Seconds() / tau)
}

// retryAfter is the base Retry-After of a queueing refusal for a wait
// estimate of est.
func (d *Dispatcher) retryAfter(est time.Duration) time.Duration {
	return min(max(est, d.cfg.QueueWait), maxRetryAfter)
}

func (d *Dispatcher) busyLocked(reason Reason, th *tenantHost, k int) *Busy {
	return &Busy{Reason: reason, RetryAfter: d.retryAfter(th.estimate(k))}
}
