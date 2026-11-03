package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
)

// A coalesced fill runs on its own goroutine with the context values of the
// request that started it, so the client address standing for a principal
// that names nobody reaches the fill's upstream call. The request's inbound
// slot does not.
func TestGoDetached_KeepsTheClientAddressAndNotTheSlot(t *testing.T) {
	ctx, cancel := context.WithCancel(auth.WithClientAddress(context.Background(), "192.0.2.5"))
	ctx = WithInboundSlot(ctx, &recordingSlot{})
	type seen struct {
		key  string
		slot InboundSlot
	}
	got := make(chan seen, 1)
	goDetached(safego.NewGroup(nil, nil), "test", context.Background(), ctx, func(ctx context.Context) {
		got <- seen{auth.PrincipalKey(ctx, auth.Principal{TenantID: "t1"}), inboundSlotOf(ctx)}
	})
	cancel()
	s := <-got
	if s.key != "client:192.0.2.5" {
		t.Fatalf("principal key in the detached call = %q, want client:192.0.2.5", s.key)
	}
	if s.slot != nil {
		t.Fatal("the detached call sees the request's inbound slot")
	}
}

// recordingSlot records the Park and Reacquire calls made on it. A Reacquire
// waits for gate when it is set.
type recordingSlot struct {
	parkErr error
	gate    chan struct{}

	mu     sync.Mutex
	events []string
}

func (s *recordingSlot) record(e string) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}

func (s *recordingSlot) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

func (s *recordingSlot) Park() error {
	s.record("park")
	return s.parkErr
}

func (s *recordingSlot) Reacquire(ctx context.Context) error {
	s.record("reacquire")
	if s.gate == nil {
		return nil
	}
	select {
	case <-s.gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// deliverWith delivers art for a request holding slot and reads the body to
// its end.
func deliverWith(ctx context.Context, gw *Gateway, slot InboundSlot, art registry.Artifact, adapter registry.Adapter) <-chan delivered {
	return deliverAsync(WithInboundSlot(ctx, slot), gw, art, adapter, DeliverOptions{})
}

func eventsAre(t *testing.T, what string, slot *recordingSlot, want ...string) {
	t.Helper()
	if got := slot.seen(); !slices.Equal(got, want) {
		t.Fatalf("%s: slot calls %v, want %v", what, got, want)
	}
}

// Requests waiting on a fill park their slots, are still counted as its
// waiters, and take a slot again once the file is committed; a hit never
// parks.
func TestInbound_AFillSubscriberParksUntilTheCommitAndAHitNever(t *testing.T) {
	gw, group, _ := fillGateway(t, newCommitStore())
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	art := fillArtifact
	key := storageKey(robustnessPrincipal, art)

	noGoroutineLeak(t, group, func() {
		a, b := &recordingSlot{}, &recordingSlot{}
		first, second := deliverWith(context.Background(), gw, a, art, adapter), deliverWith(context.Background(), gw, b, art, adapter)
		joined(t, gw, key, 2)
		s, _ := gw.fills.Load(key)
		if n := s.waitersCount().Load(); n != 2 {
			t.Fatalf("waiters = %d, want the 2 parked subscribers", n)
		}
		eventsAre(t, "a subscriber before the commit", a, "park")
		eventsAre(t, "a subscriber before the commit", b, "park")
		close(adapter.release)
		for _, ch := range []<-chan delivered{first, second} {
			if r := receive(t, "a subscriber", ch); r.err != nil || string(r.body) != "tarball-bytes" {
				t.Fatalf("a subscriber: %q, err %v", r.body, r.err)
			}
		}
		eventsAre(t, "a subscriber after the commit", a, "park", "reacquire")
		eventsAre(t, "a subscriber after the commit", b, "park", "reacquire")

		hit := &recordingSlot{}
		if r := receive(t, "a hit", deliverWith(context.Background(), gw, hit, art, adapter)); r.err != nil || !r.d.Hit {
			t.Fatalf("the hit: hit=%v err %v", r.d.Hit, r.err)
		}
		eventsAre(t, "a hit", hit)
	})
}

// A request its parked cap refuses is refused before it starts or joins a
// fill.
func TestInbound_ARefusedParkStartsNoFill(t *testing.T) {
	gw, group, _ := fillGateway(t, newCommitStore())
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	full := errors.New("parked cap full")
	noGoroutineLeak(t, group, func() {
		r := receive(t, "the refused request", deliverWith(context.Background(), gw, &recordingSlot{parkErr: full}, fillArtifact, adapter))
		if !errors.Is(r.err, full) {
			t.Fatalf("err = %v, want the park's refusal", r.err)
		}
	})
	if n := adapter.calls.Load(); n != 0 {
		t.Fatalf("upstream fetches = %d, want none", n)
	}
	if _, ok := gw.fills.Load(storageKey(robustnessPrincipal, fillArtifact)); ok {
		t.Fatal("a fill session was left for the refused request")
	}
}

// A parked request whose client leaves stops waiting without taking a slot
// again, and leaves nothing running for itself.
func TestInbound_AParkedRequestWhoseClientLeftDoesNotResume(t *testing.T) {
	gw, group, _ := fillGateway(t, newCommitStore())
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	key := storageKey(robustnessPrincipal, fillArtifact)
	slot := &recordingSlot{}
	noGoroutineLeak(t, group, func() {
		ctx, cancel := context.WithCancel(context.Background())
		ch := deliverWith(ctx, gw, slot, fillArtifact, adapter)
		joined(t, gw, key, 1)
		cancel()
		if r := receive(t, "the request", ch); !errors.Is(r.err, context.Canceled) {
			t.Fatalf("err = %v, want the client's cancel", r.err)
		}
		close(adapter.release)
	})
	eventsAre(t, "a request whose client left", slot, "park")
}

// firstByteAdapter is tailAdapter whose upstream sends nothing until first is
// closed.
type firstByteAdapter struct {
	*tailAdapter
	first chan struct{}
}

func (a firstByteAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	rc, err := a.tailAdapter.Fetch(ctx, art)
	if err != nil {
		return nil, err
	}
	return &firstByteBody{tailBody: rc.(*tailBody), first: a.first}, nil
}

type firstByteBody struct {
	*tailBody
	first   chan struct{}
	started bool
}

func (b *firstByteBody) Read(p []byte) (int, error) {
	if !b.started {
		select {
		case <-b.first:
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
		b.started = true
	}
	return b.tailBody.Read(p)
}

// A request that may tail a fill parks until the fill's first bytes are
// readable, then takes a slot again and tails, before the commit.
func TestInbound_ATailParksUntilTheFirstFlushedByte(t *testing.T) {
	store := newCommitStore()
	gw, group, _ := fillGateway(t, store)
	body := fillOf(2 << 20)
	adapter := firstByteAdapter{tailAdapter: &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}, first: make(chan struct{})}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)
	key := storageKey(robustnessPrincipal, art)
	slot := &recordingSlot{gate: make(chan struct{})}

	noGoroutineLeak(t, group, func() {
		ch := deliverWith(context.Background(), gw, slot, art, adapter)
		joined(t, gw, key, 1)
		time.Sleep(50 * time.Millisecond)
		eventsAre(t, "before the first byte", slot, "park")
		close(adapter.first)
		waitUntil(t, "the tail takes a slot again", func() bool { return len(slot.seen()) == 2 })
		eventsAre(t, "with the first bytes flushed", slot, "park", "reacquire")
		if store.committed.Load() != 0 {
			t.Fatal("committed before the upstream sent the whole file")
		}
		close(slot.gate)
		close(adapter.release)
		r := receive(t, "the tail", ch)
		if r.err != nil || !r.d.Tail || !bytes.Equal(r.body, body) {
			t.Fatalf("tail=%v %d bytes, err %v; want the whole file tailed", r.d.Tail, len(r.body), r.err)
		}
	})
	eventsAre(t, "after the tail", slot, "park", "reacquire")
}
