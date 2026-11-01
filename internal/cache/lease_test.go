package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// memLeaser is a FetchLeaser shared by several gateways in one process, the way
// a Valkey instance is shared by several replicas.
type memLeaser struct {
	mu       sync.Mutex
	held     map[string]string // key -> holder
	outcomes map[string]Outcome
	seq      int
	acquires int
	err      error
}

func newMemLeaser() *memLeaser {
	return &memLeaser{held: map[string]string{}, outcomes: map[string]Outcome{}}
}

func (l *memLeaser) Acquire(_ context.Context, key string, _ time.Duration) (FetchLease, bool, string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquires++
	if l.err != nil {
		return nil, false, "", l.err
	}
	if holder, taken := l.held[key]; taken {
		return nil, false, holder, nil
	}
	l.seq++
	holder := "holder-" + string(rune('a'+l.seq))
	l.held[key] = holder
	return &memLease{l: l, key: key, holder: holder}, true, holder, nil
}

func (l *memLeaser) Outcome(_ context.Context, holder string) (Outcome, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return Outcome{}, false, l.err
	}
	o, ok := l.outcomes[holder]
	return o, ok, nil
}

func (l *memLeaser) holds(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.held[key]
	return ok
}

// expire drops a lease as its TTL would, leaving no outcome.
func (l *memLeaser) expire(key string) {
	l.mu.Lock()
	delete(l.held, key)
	l.mu.Unlock()
}

type memLease struct {
	l      *memLeaser
	key    string
	holder string
}

func (m *memLease) Extend(context.Context, time.Duration) bool { return m.l.holds(m.key) }

func (m *memLease) Release(_ context.Context, o Outcome) {
	m.l.mu.Lock()
	defer m.l.mu.Unlock()
	if m.l.held[m.key] == m.holder {
		delete(m.l.held, m.key)
		m.l.outcomes[m.holder] = o
	}
}

func replica(t *testing.T, store storage.Store, adapter registry.Adapter, leaser FetchLeaser) *Gateway {
	t.Helper()
	gw := robustnessGateway(t, store, adapter)
	gw.Leaser = leaser
	gw.leasePoll = 5 * time.Millisecond
	return gw
}

// Replicas that all miss on one cold artifact make one upstream fetch between
// them, not one each.
func TestLease_ReplicasMakeOneUpstreamFetch(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	a, b, c := replica(t, store, upstream, leaser), replica(t, store, upstream, leaser), replica(t, store, upstream, leaser)

	results := make(chan error, 3)
	for _, gw := range []*Gateway{a, b, c} {
		go func() { results <- fetchFor(gw, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	}
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // the others are queued behind the lease
	close(upstream.release)
	for range 3 {
		if err := <-results; err != nil {
			t.Fatalf("fetch: %v", err)
		}
	}
	if n := upstream.calls.Load(); n != 1 {
		t.Fatalf("the upstream was fetched %d times, want 1", n)
	}
	if leaser.holds(storageKey(robustnessPrincipal, robustnessArtifact)) {
		t.Fatal("the lease was not released")
	}
}

// If the replica holding the lease dies, a waiting one takes over.
func TestLease_AWaiterTakesOverWhenTheHolderDies(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "dead replica"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, store, adapter, leaser)

	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
	time.Sleep(30 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("returned while another replica held the lease: %v", err)
	default:
	}
	leaser.expire(key)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("fetch after takeover: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the waiter never took over")
	}
}

// A lease store that is down must not stop fetches.
func TestLease_FailsOpenWhenTheLeaseStoreErrors(t *testing.T) {
	leaser := newMemLeaser()
	leaser.err = errors.New("valkey down")
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, memstore.New(), adapter, leaser)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream calls = %d, want 1", adapter.calls)
	}
}

// A waiter waits on a holder that keeps its lease for as long as a request
// waits on it, never fetching the file itself, and stops once none does.
func TestLease_AWaiterStopsOnceNoRequestWaits(t *testing.T) {
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "slow replica"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, memstore.New(), adapter, leaser)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, _, err := gw.FetchWithAdapter(ctx, robustnessPrincipal, robustnessArtifact, adapter); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the request's deadline", err)
	}
	waitUntil(t, "the fill stops waiting", func() bool { return gw.fills.Len() == 0 })
	if adapter.calls != 0 {
		t.Fatalf("upstream calls = %d, want none while the holder keeps its lease", adapter.calls)
	}
}

// Holding the lease is renewed while a long fetch runs.
func TestLease_IsExtendedWhileFetching(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	gw := replica(t, store, upstream, leaser)
	gw.leaseTTL = 30 * time.Millisecond

	var extends int
	var mu sync.Mutex
	gw.Leaser = countingExtender{FetchLeaser: leaser, extends: &extends, mu: &mu}

	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(upstream.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if extends == 0 {
		t.Fatal("the lease was never extended during a fetch longer than its TTL")
	}
}

type countingExtender struct {
	FetchLeaser
	extends *int
	mu      *sync.Mutex
}

func (c countingExtender) Acquire(ctx context.Context, key string, ttl time.Duration) (FetchLease, bool, string, error) {
	lease, ok, holder, err := c.FetchLeaser.Acquire(ctx, key, ttl)
	if !ok || err != nil {
		return lease, ok, holder, err
	}
	return countingLease{FetchLease: lease, extends: c.extends, mu: c.mu}, true, holder, nil
}

type countingLease struct {
	FetchLease
	extends *int
	mu      *sync.Mutex
}

func (c countingLease) Extend(ctx context.Context, ttl time.Duration) bool {
	c.mu.Lock()
	*c.extends++
	c.mu.Unlock()
	return c.FetchLease.Extend(ctx, ttl)
}

// existsCountingStore counts how often the gateway asks storage whether an
// object exists.
type existsCountingStore struct {
	*memstore.Store
	n atomic.Int32
}

func (s *existsCountingStore) Exists(ctx context.Context, key string) (bool, error) {
	s.n.Add(1)
	return s.Store.Exists(ctx, key)
}

// failingAdapter cannot fetch.
type failingAdapter struct{ fakeAdapter }

func (a *failingAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	a.calls++
	return nil, errors.New("upstream unreachable")
}

// When the holder's fetch is refused, the replicas waiting behind it are told
// so by the lease store, instead of each fetching the file to be refused in turn.
func TestLease_AWaiterIsToldARefusalWithoutFetching(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()

	gate := newGatedAttestation()
	holderUpstream := &attestingAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: "malicious-bytes"}, has: true, state: registry.VerificationInvalid}
	holder := replica(t, store, holderUpstream, leaser)
	holder.Signatures = signature.New(nil)
	holder.Attestation = gate

	waiterUpstream := &fakeAdapter{name: "npm", body: "malicious-bytes"}
	waiter := replica(t, store, waiterUpstream, leaser)

	holderDone := make(chan error, 1)
	go func() { holderDone <- fetchFor(holder, robustnessArtifact, holderUpstream, FetchModeCacheFirst) }()
	gate.waitEntered(t) // the holder has the lease and is checking

	waiterDone := make(chan error, 1)
	go func() { waiterDone <- fetchFor(waiter, robustnessArtifact, waiterUpstream, FetchModeCacheFirst) }()
	time.Sleep(40 * time.Millisecond)
	close(gate.release)

	if err := <-holderDone; !errors.As(err, new(*ErrAttestationBlocked)) {
		t.Fatalf("holder: %v, want its own refusal", err)
	}
	select {
	case err := <-waiterDone:
		var peer *ErrRefusedByPeer
		if !errors.As(err, &peer) || peer.Kind != RefusalPolicy || peer.Reason == "" {
			t.Fatalf("waiter: %v, want to be told the holder's refusal", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the waiter never learned the outcome")
	}
	if waiterUpstream.calls != 0 {
		t.Fatalf("the waiter fetched the refused file %d time(s)", waiterUpstream.calls)
	}
}

// When the holder's fetch fails for a reason of its own (the upstream was
// unreachable), a waiter tries it once rather than inheriting the failure.
func TestLease_AFailedHolderLetsAWaiterTryOnce(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()

	blocked := &blockingAdapter{name: "npm", body: "unused", release: make(chan struct{})}
	failing := &failingAfterRelease{blockingAdapter: blocked}
	holder := replica(t, store, failing, leaser)
	waiterUpstream := &fakeAdapter{name: "npm", body: "good bytes"}
	waiter := replica(t, store, waiterUpstream, leaser)

	holderDone := make(chan error, 1)
	go func() { holderDone <- fetchFor(holder, robustnessArtifact, failing, FetchModeCacheFirst) }()
	for blocked.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waiterDone := make(chan error, 1)
	go func() { waiterDone <- fetchFor(waiter, robustnessArtifact, waiterUpstream, FetchModeCacheFirst) }()
	time.Sleep(40 * time.Millisecond)
	close(blocked.release)

	if err := <-holderDone; err == nil {
		t.Fatal("the holder's fetch should have failed")
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("waiter: %v, want it to fetch for itself", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the waiter never took over")
	}
	if waiterUpstream.calls != 1 {
		t.Fatalf("the waiter made %d upstream calls, want 1", waiterUpstream.calls)
	}
}

// failingAfterRelease blocks, then fails, with err when set.
type failingAfterRelease struct {
	*blockingAdapter
	err error
}

func (a *failingAfterRelease) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	<-a.release
	if a.err != nil {
		return nil, a.err
	}
	return nil, errors.New("upstream unreachable")
}

// A holder refused an upstream slot releases its lease as busy, and a waiter
// watching it fetches for itself at once.
func TestLease_ABusyHolderLetsAWaiterFetchAtOnce(t *testing.T) {
	if got := outcomeOf(fmt.Errorf("cache: fetch upstream: %w", &ErrUpstreamBusy{Reason: "upstream_queue_wait"})); got.Status != OutcomeBusy {
		t.Fatalf("outcome of a busy refusal = %+v, want busy", got)
	}
	store := memstore.New()
	leaser := newWatchingLeaser()
	blocked := &blockingAdapter{name: "npm", body: "unused", release: make(chan struct{})}
	busy := &failingAfterRelease{blockingAdapter: blocked, err: &ErrUpstreamBusy{RetryAfter: time.Second, Reason: "upstream_queue_wait"}}
	holder := replica(t, store, busy, leaser)
	waiterUpstream := &fakeAdapter{name: "npm", body: "good bytes"}
	waiter := replica(t, store, waiterUpstream, leaser)
	waiter.leasePoll, waiter.leaseRecheck = time.Hour, time.Hour // only the notice wakes it

	holderDone := make(chan error, 1)
	go func() { holderDone <- fetchFor(holder, robustnessArtifact, busy, FetchModeCacheFirst) }()
	for blocked.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waiterDone := make(chan error, 1)
	go func() { waiterDone <- fetchFor(waiter, robustnessArtifact, waiterUpstream, FetchModeCacheFirst) }()
	time.Sleep(40 * time.Millisecond)
	close(blocked.release)

	if err := <-holderDone; !isBusy(err) {
		t.Fatalf("holder: %v, want the busy refusal", err)
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("waiter: %v, want it to fetch for itself", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the waiter never took over")
	}
	if waiterUpstream.calls != 1 {
		t.Fatalf("the waiter made %d upstream calls, want 1", waiterUpstream.calls)
	}
	leaser.memLeaser.mu.Lock()
	defer leaser.memLeaser.mu.Unlock()
	for _, o := range leaser.outcomes {
		if o.Status == OutcomeBusy {
			return
		}
	}
	t.Fatalf("outcomes published = %+v, want the holder's busy one", leaser.outcomes)
}

// An outcome belongs to the holder that published it. A refusal left by an
// earlier holder must not be applied to a fetch made by a later one.
func TestLease_AnEarlierHoldersOutcomeIsNotAppliedToALaterOne(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.outcomes["old-holder"] = Outcome{Status: OutcomeRefused, Kind: RefusalPolicy, Reason: "blocked long ago"}
	leaser.held[key] = "new-holder"

	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, store, adapter, leaser)
	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
	time.Sleep(40 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("returned %v while the new holder was still working", err)
	default:
	}
	leaser.expire(key)
	if err := <-done; err != nil {
		t.Fatalf("fetch: %v", err)
	}
}

// hookedLeaser runs beforeAcquire ahead of each Acquire, to make something
// happen in the gap between a waiter's outcome check and its acquire.
type hookedLeaser struct {
	*memLeaser
	beforeAcquire func(call int)
	calls         int
}

func (h *hookedLeaser) Acquire(ctx context.Context, key string, ttl time.Duration) (FetchLease, bool, string, error) {
	h.calls++
	if h.beforeAcquire != nil {
		h.beforeAcquire(h.calls)
	}
	return h.memLeaser.Acquire(ctx, key, ttl)
}

// If the holder ends between the waiter's outcome check and its acquire, the
// waiter takes a free lease. It must still honour the outcome it just missed,
// not fetch the refused file itself.
func TestLease_AnOutcomeMissedByAHairIsStillHonoured(t *testing.T) {
	mem := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	mem.held[key] = "holder-x"
	h := &hookedLeaser{memLeaser: mem}
	h.beforeAcquire = func(call int) {
		if call == 2 { // the holder ends after the waiter looked and before it acquires
			mem.mu.Lock()
			delete(mem.held, key)
			mem.outcomes["holder-x"] = Outcome{Status: OutcomeRefused, Kind: RefusalPolicy, Reason: "the build provenance does not verify"}
			mem.mu.Unlock()
		}
	}
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, memstore.New(), adapter, h)

	err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst)
	var peer *ErrRefusedByPeer
	if !errors.As(err, &peer) {
		t.Fatalf("err = %v, want the holder's refusal", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("the waiter fetched the refused file %d time(s)", adapter.calls)
	}
	if mem.holds(key) {
		t.Fatal("the waiter kept the lease it took")
	}
}

// A stored outcome ends the wait directly; the waiter does not poll storage for
// the object while the lease store can say.
func TestLease_AStoredOutcomeEndsTheWaitWithoutPollingStorage(t *testing.T) {
	store := &existsCountingStore{Store: memstore.New()}
	leaser := newMemLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	holder := replica(t, store, upstream, leaser)
	waiter := replica(t, store, upstream, leaser)

	holderDone := make(chan error, 1)
	go func() { holderDone <- fetchFor(holder, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waiterDone := make(chan error, 1)
	go func() { waiterDone <- fetchFor(waiter, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	time.Sleep(200 * time.Millisecond) // many polls
	store.n.Store(0)
	close(upstream.release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	if err := <-waiterDone; err != nil {
		t.Fatal(err)
	}
	if upstream.calls.Load() != 1 {
		t.Fatalf("upstream calls = %d", upstream.calls.Load())
	}
}

// A waiter asks the lease store, never storage, while it waits.
func TestLease_AWaiterDoesNotAskStorageWhileItWaits(t *testing.T) {
	store := &existsCountingStore{Store: memstore.New()}
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "slow holder"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, store, adapter, leaser)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, _, _ = gw.FetchWithAdapter(ctx, robustnessPrincipal, robustnessArtifact, adapter)
	waitUntil(t, "the fill stops waiting", func() bool { return gw.fills.Len() == 0 })
	leaser.mu.Lock()
	polls := leaser.acquires
	leaser.mu.Unlock()
	if polls < 10 {
		t.Fatalf("only %d polls of the lease store in 300ms", polls)
	}
	if got := store.n.Load(); got != 0 {
		t.Fatalf("%d storage checks while waiting on the holder, want none", got)
	}
}

// watchingLeaser is memLeaser telling waiters of outcomes, and counting the
// calls made to it.
type watchingLeaser struct {
	*memLeaser
	calls    atomic.Int32
	mu       sync.Mutex
	watchers map[string][]chan struct{}
}

func newWatchingLeaser() *watchingLeaser {
	return &watchingLeaser{memLeaser: newMemLeaser(), watchers: map[string][]chan struct{}{}}
}

func (w *watchingLeaser) Acquire(ctx context.Context, key string, ttl time.Duration) (FetchLease, bool, string, error) {
	w.calls.Add(1)
	lease, ok, holder, err := w.memLeaser.Acquire(ctx, key, ttl)
	if ok {
		lease = &notifyingLease{FetchLease: lease, w: w, holder: holder}
	}
	return lease, ok, holder, err
}

func (w *watchingLeaser) Outcome(ctx context.Context, holder string) (Outcome, bool, error) {
	w.calls.Add(1)
	return w.memLeaser.Outcome(ctx, holder)
}

func (w *watchingLeaser) WatchOutcome(holder string) (<-chan struct{}, func()) {
	c := make(chan struct{})
	w.mu.Lock()
	w.watchers[holder] = append(w.watchers[holder], c)
	w.mu.Unlock()
	return c, func() {}
}

// publish wakes holder's watchers, as the lease store does on a release.
func (w *watchingLeaser) publish(holder string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.watchers[holder] {
		close(c)
	}
	delete(w.watchers, holder)
}

type notifyingLease struct {
	FetchLease
	w      *watchingLeaser
	holder string
}

func (l *notifyingLease) Release(ctx context.Context, o Outcome) {
	l.FetchLease.Release(ctx, o)
	l.w.publish(l.holder)
}

// A waiter on a lease store that tells it of outcomes is woken by the
// holder's, not by polling, and asks the store a handful of times.
func TestLease_AWatcherIsWokenByTheOutcome(t *testing.T) {
	store := memstore.New()
	leaser := newWatchingLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	holder, waiter := replica(t, store, upstream, leaser), replica(t, store, upstream, leaser)
	holder.leasePoll, waiter.leasePoll = time.Minute, time.Minute
	holder.leaseRecheck, waiter.leaseRecheck = time.Minute, time.Minute

	holderDone := make(chan error, 1)
	go func() { holderDone <- fetchFor(holder, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	waiterDone := make(chan error, 1)
	go func() { waiterDone <- fetchFor(waiter, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	time.Sleep(100 * time.Millisecond)
	close(upstream.release)
	if err := <-holderDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter was not woken by the outcome")
	}
	if n := upstream.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
	if n := leaser.calls.Load(); n > 8 {
		t.Fatalf("%d calls to the lease store for one fill and one waiter, want a handful", n)
	}
}

// A notice that never comes is covered by looking again now and then.
func TestLease_AWatcherLooksAgainWithoutANotice(t *testing.T) {
	leaser := newWatchingLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "holder-lost"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	store := memstore.New()
	gw := replica(t, store, adapter, leaser)
	gw.leasePoll, gw.leaseRecheck = time.Minute, 20*time.Millisecond

	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
	time.Sleep(30 * time.Millisecond)
	// The holder stored the file and published its outcome; the notice is lost.
	if _, err := store.Put(context.Background(), key, strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	leaser.memLeaser.mu.Lock()
	delete(leaser.held, key)
	leaser.outcomes["holder-lost"] = Outcome{Status: OutcomeStored}
	leaser.memLeaser.mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter never looked again")
	}
	if adapter.calls != 0 {
		t.Fatalf("upstream calls = %d, want the holder's outcome honoured", adapter.calls)
	}
}
