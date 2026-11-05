package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// fillCommittedFor is how long a committed fill stays in the fill table, so a
// request that missed just before the commit reads the object instead of
// fetching it again.
const fillCommittedFor = 30 * time.Second

// fillFailedNeverFor is how long a fill of a file that can never be held stays
// in the fill table, answering the requests for it with the same failure
// instead of fetching it again. Nothing else is remembered: a fill refused for
// want of room is better retried, since the next request may wait for room
// that the remembered refusal would not, and an upstream's answer may have
// been to the request's own spelling of the file.
const fillFailedNeverFor = time.Minute

// fillFailedFor is how long a fill that failed with err is remembered; 0 is
// not at all, so the next request tries again.
func fillFailedFor(err error) time.Duration {
	if errors.Is(err, errSpoolNeverFits) || errors.Is(err, storage.ErrInvalidPart) {
		return fillFailedNeverFor
	}
	return 0
}

// fillOutcome is how a fill session ended.
type fillOutcome uint8

const (
	// fillStored: this replica fetched, checked and committed the file.
	fillStored fillOutcome = iota + 1
	// fillStoredByPeer: the file was in storage without this replica storing
	// it, committed by another replica's fill.
	fillStoredByPeer
	// fillRefused: a check refused the file.
	fillRefused
	// fillFailed: the attempt failed for a reason of its own; another may do
	// better.
	fillFailed
)

func (o fillOutcome) String() string {
	switch o {
	case fillStored:
		return "stored"
	case fillStoredByPeer:
		return "stored_by_peer"
	case fillRefused:
		return "refused"
	case fillFailed:
		return "failed"
	}
	return "running"
}

// What a fill is doing, for cache.fill.active.
const (
	fillQueued       = "queued"
	fillWaitingPeer  = "waiting_peer"
	fillFilling      = "filling"
	fillWaitingCheck = "waiting_check"
	fillChecking     = "checking"
	fillCommitting   = "committing"
)

// fillRecordTimeout bounds the records a fill writes after its commit, which
// the requests waiting on it wait for.
const fillRecordTimeout = 10 * time.Second

// defaultFillChecksFor is the fills on a replica of procs CPUs that check and
// commit their file at once: four per CPU, at least 16.
func defaultFillChecksFor(procs int) int { return max(16, 4*procs) }

// takeCheckSlot waits until ctx ends for one of the fills a replica checks and
// commits at once, as tenant's share of them allows, and returns its release.
func (g *Gateway) takeCheckSlot(ctx context.Context, tenant string) (func(), error) {
	return g.checkSlots.take(ctx, tenant)
}

// WithFillChecks sets how many fills on this replica check and commit their
// file at once, once it has arrived; the rest wait with their bytes held. A
// tenant holding half of them waits for another while a quarter or fewer are
// free. Zero or negative keeps the default, four per CPU and at least 16.
func WithFillChecks(n int) Option {
	return func(g *Gateway) {
		if n > 0 {
			g.checkSlots = newTenantSlots(n)
		}
	}
}

// fillSession is one cold fill of a storage key and the requests waiting on
// it. The fill runs on the gateway's goroutines, never on a request's; every
// request, the one that started it included, subscribes and waits on its own
// context, and is woken only once the file is committed or the fill has
// failed or been refused. A committed file that is still on local disk is
// served from the fill's spool.
type fillSession struct {
	done  chan struct{}
	start time.Time
	// tenant is whose fill it is, set before the fill starts.
	tenant string
	// state is the fill's own, read and written only by the fill.
	state string

	mu   sync.Mutex
	subs int // requests subscribed and not yet given the outcome
	// waiters mirrors subs, written under mu, for the upstream slot's queue
	// to read without it.
	waiters atomic.Int32
	joined  int // every request that subscribed
	ended   bool
	outcome fillOutcome
	err     error
	// stored, info and spool are what a committed fill leaves: its metadata
	// from the commit, and its bytes while a subscriber may still read them.
	stored   bool
	storedAt time.Time
	info     storage.ObjectInfo
	spool    *fillSpool
	leave    spoolLeave
	// tailCh is closed once the fill knows whether requests may tail it: tail
	// is set when a pinned fill's first bytes are readable, and stays nil for
	// a fill with no tail, or one that lost it before its first byte.
	tailCh      chan struct{}
	tail        *fillTail
	tailDecided bool
	// reported is set once one subscriber has been given the outcome to
	// report the upstream's health from.
	reported bool
	// failedUntil is when a failed fill stops answering requests for its file
	// (see fillFailedFor).
	failedUntil time.Time
	// idleCh is closed when the last subscriber stops waiting; abandoned is
	// set once the fill gives up for want of any (see abandon).
	idleCh    chan struct{}
	abandoned bool
}

// closedChan is a channel that is already closed.
var closedChan = func() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

// idle returns a channel closed once no request waits on s.
func (s *fillSession) idle() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == 0 {
		return closedChan
	}
	if s.idleCh == nil {
		s.idleCh = make(chan struct{})
	}
	return s.idleCh
}

// abandon marks s as given up if no request waits on it, so none joins it
// after, and reports whether it did.
func (s *fillSession) abandon() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs > 0 {
		return false
	}
	s.abandoned = true
	return true
}

func newFillSession() *fillSession {
	s := &fillSession{done: make(chan struct{}), tailCh: make(chan struct{}), start: time.Now(), subs: 1, joined: 1}
	s.waiters.Store(1)
	return s
}

// syncWaitersLocked mirrors subs into waiters. s.mu must be held.
func (s *fillSession) syncWaitersLocked() {
	s.waiters.Store(int32(min(max(s.subs, 0), math.MaxInt32))) //nolint:gosec // clamped to the int32 range
}

// waitersCount is the count of requests waiting on s, for the upstream
// call's queue; nil for no session.
func (s *fillSession) waitersCount() *atomic.Int32 {
	if s == nil {
		return nil
	}
	return &s.waiters
}

// subscribe adds a waiting request, unless the session has ended or been
// abandoned.
func (s *fillSession) subscribe() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.abandoned {
		return false
	}
	s.subs++
	s.syncWaitersLocked()
	s.joined++
	return true
}

// committed reports whether the session ended with the file in storage.
func (s *fillSession) committed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended && (s.outcome == fillStored || s.outcome == fillStoredByPeer)
}

// running reports whether the session has not ended.
func (s *fillSession) running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.ended
}

// recentFailure is the failure a fill that ended a moment ago still answers
// requests with, or nil.
func (s *fillSession) recentFailure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended || s.outcome != fillFailed || !time.Now().Before(s.failedUntil) {
		return nil
	}
	return healthReported{s.err}
}

// setStored records what the commit returned and hands over spool (nil when
// the bytes are not on local disk) for the subscribers to read, and how a
// reader moves from it to storage.
func (s *fillSession) setStored(info storage.ObjectInfo, spool *fillSpool, leave spoolLeave) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored, s.storedAt, s.info, s.spool, s.leave = true, time.Now(), info, spool, leave
}

// spoolLeaveFor is how a reader of the file committed under key with etag
// moves from its spool to store: from an offset, where store reads from one,
// and only to the object committed, by its ETag.
func (g *Gateway) spoolLeaveFor(ctx context.Context, store storage.Store, key, etag string) spoolLeave {
	rg, ok := store.(storage.RangeGetter)
	if !ok || etag == "" {
		return spoolLeave{}
	}
	ctx = context.WithoutCancel(ctx)
	return spoolLeave{
		open: func(off int64) (io.ReadCloser, bool) {
			rc, err := rg.GetRange(ctx, key, off)
			if err != nil {
				return nil, false
			}
			got := infoOf(rc).ETag
			if got == "" {
				if info, found, err := statInfo(ctx, store, key); err == nil && found {
					got = info.ETag
				}
			}
			if got != etag {
				_ = rc.Close()
				return nil, false
			}
			return rc, true
		},
		after:   durationOr(g.spoolServeFor, spoolServeFor),
		pressed: g.servingPressed,
	}
}

// servingPressed reports whether the budget of committed files being read is
// past four fifths full.
func (g *Gateway) servingPressed() bool {
	b := g.serveBudget
	return b != nil && b.inUse() > b.limit/5*4
}

// waitOrTail blocks until the session ends or ctx does; with tail set, it also
// takes the session's tail once one is offered, held (see takeTail), and says
// whether another request reports the upstream's health. A request that stops
// waiting is no longer subscribed; one tailing stays subscribed until its
// reader lets the session go. A request that parked its inbound slot (see
// park) takes one again before it tails, or once the file is committed, and
// stays parked for a fill that did not commit.
func (s *fillSession) waitOrTail(ctx context.Context, tail bool, slot InboundSlot) (*fillTail, bool, error) {
	var offered <-chan struct{}
	if tail {
		offered = s.tailCh
	}
	for {
		select {
		case <-s.done:
			if slot != nil && s.committed() {
				if err := slot.Reacquire(ctx); err != nil {
					s.unsubscribe()
					return nil, false, err
				}
			}
			return nil, false, nil
		case <-offered:
			// No tail: the fill has none, or lost it, and this request waits
			// for the commit.
			offered = nil
			if !s.offersTail() {
				continue
			}
			if slot != nil {
				if err := slot.Reacquire(ctx); err != nil {
					s.unsubscribe()
					return nil, false, err
				}
			}
			if t, reported := s.takeTail(); t != nil {
				return t, reported, nil
			}
			// The tail ended while this request waited for its slot.
			if err := s.park(slot); err != nil {
				return nil, false, err
			}
		case <-ctx.Done():
			s.unsubscribe()
			return nil, false, ctx.Err()
		}
	}
}

// park hands a subscriber's inbound slot back while the fill has nothing for
// it, unless the fill has ended. A refused park stops the subscriber waiting.
func (s *fillSession) park(slot InboundSlot) error {
	if slot == nil {
		return nil
	}
	select {
	case <-s.done:
		return nil
	default:
	}
	if err := slot.Park(); err != nil {
		s.unsubscribe()
		return err
	}
	return nil
}

func (s *fillSession) unsubscribe() {
	s.mu.Lock()
	s.subs--
	s.syncWaitersLocked()
	if s.subs == 0 && s.idleCh != nil {
		close(s.idleCh)
		s.idleCh = nil
	}
	spool := s.dropSpoolLocked()
	s.mu.Unlock()
	spool.releaseIfSet()
}

// dropSpoolLocked takes the session's hold on its spool once it has ended
// and nobody is left to read it, for the caller to release.
func (s *fillSession) dropSpoolLocked() *fillSpool {
	if !s.ended || s.subs > 0 {
		return nil
	}
	spool := s.spool
	s.spool = nil
	return spool
}

func (s *fillSpool) releaseIfSet() {
	if s != nil {
		s.release()
	}
}

// fillResult is the outcome as one subscriber is given it.
type fillResult struct {
	outcome fillOutcome
	err     error
	info    storage.ObjectInfo
	// body reads the committed file from the spool; nil when the file is
	// read from storage.
	body io.ReadCloser
	// reported is set for every subscriber but the first: that one reports
	// the upstream's health, for all of them.
	reported bool
}

// result gives a subscriber the ended session's outcome, and stops counting
// it as waiting.
func (s *fillSession) result() fillResult {
	s.mu.Lock()
	r := fillResult{outcome: s.outcome, err: s.err, info: s.info, reported: s.reported}
	s.reported = true
	if body, err := s.openLocked(); err == nil {
		r.body = body
	}
	s.subs--
	s.syncWaitersLocked()
	spool := s.dropSpoolLocked()
	s.mu.Unlock()
	spool.releaseIfSet()
	return r
}

// errNotCommitted refuses a reader of a spool whose file was not committed.
var errNotCommitted = errors.New("cache: the fill did not commit the file")

// openLocked is the only way to a reader of a fill's spool, and it gives one
// only for a file that passed every check and was committed.
func (s *fillSession) openLocked() (io.ReadCloser, error) {
	if s.outcome != fillStored || s.spool == nil {
		return nil, errNotCommitted
	}
	return s.spool.reader(s.info.Size, s.leave), nil
}

// joinFill subscribes the caller to key's fill session, starting a new one
// when none is running (created). A fill that committed a moment ago is
// returned as it is, without subscribing (committed), and one that failed a
// moment ago gives its failure (failed), unless fresh asks for a new fill in
// their place.
func (g *Gateway) joinFill(key, tenantID string, fresh bool) (s *fillSession, created, committed bool, failed error) {
	g.fills.Update(key, func(old *fillSession, ok bool) (*fillSession, bool) {
		if ok {
			if old.subscribe() {
				s = old
				return old, true
			}
			if !fresh && old.committed() {
				s, committed = old, true
				return old, true
			}
			if err := old.recentFailure(); !fresh && err != nil {
				s, failed = old, err
				return old, true
			}
		}
		s, created = newFillSession(), true
		s.tenant = tenantID
		return s, true
	})
	return s, created, committed, failed
}

// joinRunningFill answers a cache_first miss of art from the fill of its key
// that is running, or with the failure of one that ended a moment ago,
// without asking storage for the object. ok is false when there is no such
// fill, for the caller to look in storage as usual.
func (g *Gateway) joinRunningFill(ctx context.Context, principal auth.Principal, key string, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (d Delivery, ok bool, err error) {
	s, found := g.fills.Load(key)
	if !found {
		return Delivery{}, false, nil
	}
	if err := s.recentFailure(); err != nil {
		recordCacheResult(ctx, g, principal.TenantID, art.Ecosystem, false)
		g.countRefusal(ctx, principal.TenantID, art.Ecosystem, "remembered")
		return Delivery{}, true, err
	}
	if !s.running() {
		return Delivery{}, false, nil
	}
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return Delivery{}, true, err
	}
	recordCacheResult(ctx, g, principal.TenantID, art.Ecosystem, false)
	d, err = g.deliverFill(ctx, principal, store, key, art, adapter, opts)
	return d, true, err
}

// forgetFill removes s from the fill table, if it is still there.
func (g *Gateway) forgetFill(key string, s *fillSession) {
	g.fills.Update(key, func(old *fillSession, ok bool) (*fillSession, bool) {
		return old, ok && old != s
	})
}

// deliverFill answers a cache_first miss of key from its fill session. The
// request's inbound slot is parked first, so a request its parked cap refuses
// starts no fill.
func (g *Gateway) deliverFill(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (Delivery, error) {
	slot := inboundSlotOf(ctx)
	for fresh := false; ; fresh = true {
		if slot != nil {
			if err := slot.Park(); err != nil {
				return Delivery{}, err
			}
		}
		s, created, committed, failed := g.joinFill(key, principal.TenantID, fresh)
		if failed != nil {
			g.countRefusal(ctx, principal.TenantID, art.Ecosystem, "remembered")
			return Delivery{}, failed
		}
		if committed {
			// Stored after this request looked: it is read like any stored
			// object, unless it has gone again, when a new fill is started.
			if slot != nil {
				if err := slot.Reacquire(ctx); err != nil {
					return Delivery{}, err
				}
			}
			d, found, err := g.serveFilled(ctx, principal, store, key, art, adapter, opts, nil, storage.ObjectInfo{Size: -1})
			if found || err != nil {
				return d, err
			}
			continue
		}
		if created {
			g.goDetached("cache.fill")(ctx, func(fillCtx context.Context) {
				g.runFill(fillCtx, s, store, key, principal, art, adapter)
			})
		}
		return g.awaitFill(ctx, s, principal, store, key, art, adapter, opts, slot)
	}
}

// awaitFill waits on s for this request and answers it with the outcome. A
// committed file is cleared against the policy as it stands now, for this
// request, like any other stored object: a request that waited is held to the
// same controls as one that did not. A request that may tail the fill (see
// mayTail) is answered from its spool once the first bytes are there. slot is
// the request's inbound slot, parked while it waits.
func (g *Gateway) awaitFill(ctx context.Context, s *fillSession, principal auth.Principal, store storage.Store, key string, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions, slot InboundSlot) (Delivery, error) {
	start := time.Now()
	wait := func(outcome string) {
		g.fillWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(tenantAttr(principal.TenantID), attribute.String("outcome", outcome)))
	}
	t, reported, err := s.waitOrTail(ctx, opts.tail, slot)
	if err != nil {
		wait("left")
		return Delivery{}, err
	}
	if t != nil {
		wait("tailing")
		return g.serveTail(ctx, t, principal, art, adapter, reported)
	}
	r := s.result()
	wait(r.outcome.String())
	if r.outcome != fillStored && r.outcome != fillStoredByPeer {
		if r.reported {
			return Delivery{}, healthReported{r.err}
		}
		return Delivery{}, r.err
	}
	info := storage.ObjectInfo{Size: -1}
	if r.outcome == fillStored {
		info = r.info
	}
	d, found, err := g.serveFilled(ctx, principal, store, key, art, adapter, opts, r.body, info)
	if err == nil && !found {
		err = storage.ErrNotFound
	}
	d.HealthReported = r.reported
	return d, err
}

// serveFilled serves key, which a fill has stored: the request's own
// clearToServe, then a redirect where opts allow, else body (the fill's spool)
// or a read of storage. info is what the commit reported, Size -1 when this
// replica did not commit. found is false when the object is not in storage.
func (g *Gateway) serveFilled(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions, body io.ReadCloser, info storage.ObjectInfo) (Delivery, bool, error) {
	if err := g.clearToServe(ctx, principal, art, key, adapter); err != nil {
		closeBody(body)
		return Delivery{}, true, err
	}
	if opts.Redirect {
		size := info.Size
		if size < 0 {
			if n, ok, err := statKey(ctx, store, key); err == nil && ok {
				size = n
			}
		}
		if p, ok := g.presignForDelivery(ctx, store, key, size, opts); ok {
			closeBody(body)
			return Delivery{Redirect: &p}, true, nil
		}
	}
	if body != nil {
		return Delivery{Body: body, Info: info}, true, nil
	}
	rc, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return Delivery{}, false, nil
	}
	if err != nil {
		return Delivery{}, true, err
	}
	return Delivery{Body: rc, Info: infoOf(rc)}, true, nil
}

func closeBody(rc io.ReadCloser) {
	if rc != nil {
		_ = rc.Close()
	}
}

// runFill runs s's fill and ends the session with how it went. A fill that
// failed after the fill stop context ended is ErrFillStopped, whatever the
// failure looked like; one that panicked is failed, and frees the key.
func (g *Gateway) runFill(ctx context.Context, s *fillSession, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) {
	var err error
	finished := false
	defer func() {
		if !finished {
			err = fmt.Errorf("cache: fill of %q panicked", key)
		}
		g.finishFill(key, s, err)
	}()
	err = g.populateShared(ctx, store, key, principal, art, adapter, s)
	if err != nil && ctx.Err() != nil {
		err = ErrFillStopped
	}
	finished = true
}

// finishFill ends s and wakes its subscribers. A committed session stays in
// the table for fillCommittedFor; any other leaves it now, so the next request
// starts a new fill.
func (g *Gateway) finishFill(key string, s *fillSession, err error) {
	s.mu.Lock()
	stored := s.stored
	s.mu.Unlock()
	outcome := fillFailed
	switch {
	case err == nil && stored:
		outcome = fillStored
	case err == nil:
		outcome = fillStoredByPeer
	case outcomeOf(err).Status == OutcomeRefused:
		outcome = fillRefused
	}
	keep := fillCommittedFor
	switch outcome {
	case fillFailed:
		keep = fillFailedFor(err)
	case fillRefused:
		keep = 0
	}
	s.mu.Lock()
	s.failedUntil = time.Now().Add(keep)
	s.mu.Unlock()
	if keep > 0 {
		time.AfterFunc(keep, func() { g.forgetFill(key, s) })
	} else {
		g.forgetFill(key, s)
	}

	s.mu.Lock()
	s.ended, s.outcome, s.err = true, outcome, err
	if outcome != fillStored {
		s.info = storage.ObjectInfo{}
	}
	joined := s.joined
	spool := s.dropSpoolLocked()
	close(s.done)
	s.mu.Unlock()
	spool.releaseIfSet()
	// A tail still waiting for the commit learns the outcome now.
	s.stopTail()

	ctx := context.Background()
	g.enterFillState(s, "")
	g.fillDuration.Record(ctx, time.Since(s.start).Seconds(), metric.WithAttributes(tenantAttr(s.tenant), attribute.String("outcome", outcome.String())))
	g.fillSubscribers.Record(ctx, int64(joined), metric.WithAttributes(tenantAttr(s.tenant)))
}

// enterFillState moves s to state ("" once it has ended), for cache.fill.active.
func (g *Gateway) enterFillState(s *fillSession, state string) {
	if s == nil || s.state == state {
		return
	}
	ctx := context.Background()
	if s.state != "" {
		g.fillActive.Add(ctx, -1, metric.WithAttributes(tenantAttr(s.tenant), attribute.String("state", s.state)))
	}
	if state != "" {
		g.fillActive.Add(ctx, 1, metric.WithAttributes(tenantAttr(s.tenant), attribute.String("state", state)))
	}
	s.state = state
}

// healthReported is a fill's failure as it is given to every request waiting
// on the fill but one, which reports the upstream's health for all of them.
type healthReported struct{ error }

func (e healthReported) Unwrap() error { return e.error }

// HealthReported reports whether err is the failure of a fill whose upstream
// health another request waiting on the same fill reports, so that recording
// it again would count one failure many times. Delivery.HealthReported says
// the same of a fill that succeeded.
func HealthReported(err error) bool {
	var r healthReported
	return errors.As(err, &r)
}
