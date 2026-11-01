package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// A cold fetch past a cap's wait line is refused at once, not after the
// queue wait, and holds nothing.
func TestUpstreamInflight_ABurstPastTheQueueIsRefusedAtOnce(t *testing.T) {
	gw := inflightGateway(0, 1, time.Minute)
	WithUpstreamQueue(2)(gw)
	held := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	var dones []<-chan error
	for i := range 3 { // one holds the slot, two wait
		dones = append(dones, fetchInBackground(gw, p, coldArt(fmt.Sprintf("q%d", i)), held))
		if i == 0 {
			waitUntil(t, "the first holds the slot", func() bool { return held.fetches.Load() == 1 })
		}
	}
	waitUntil(t, "two wait", func() bool { return gw.inflightCaps.slots.Waiting() == 2 })

	start := time.Now()
	_, _, err := gw.FetchWithAdapter(context.Background(), p, coldArt("over"), held)
	if !isBusy(err) || time.Since(start) > time.Second {
		t.Fatalf("err = %v after %s, want ErrUpstreamBusy at once", err, time.Since(start))
	}
	close(held.release)
	for _, done := range dones {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, "tenant:a:npm")
}

// A Retry-After is never before the wait it stands for, and the clients
// refused together are told different ones.
func TestJitteredRetryAfter_SpreadsFromTheWaitUp(t *testing.T) {
	seen := map[time.Duration]bool{}
	for range 200 {
		got := JitteredRetryAfter(10 * time.Second)
		requireRetryAfter(t, got, 10*time.Second)
		seen[got] = true
	}
	if len(seen) < 3 {
		t.Fatalf("200 refusals were told only %d different Retry-Afters", len(seen))
	}
	if got := JitteredRetryAfter(0); got != time.Second {
		t.Fatalf("no wait: %s, want 1s", got)
	}
}

// A request for a file whose fill is running joins it without asking storage
// for the object.
func TestFill_JoiningARunningFillAsksStorageNothing(t *testing.T) {
	store := newCountingStore(0)
	gw, group, dir := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	key := storageKey(robustnessPrincipal, fillArtifact)

	noGoroutineLeak(t, group, func() {
		first := deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})
		joined(t, gw, key, 1)
		gets := store.ops.get.Load()
		var rest []<-chan delivered
		for range 5 {
			rest = append(rest, deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
		}
		joined(t, gw, key, 6)
		if got := store.ops.get.Load(); got != gets {
			t.Fatalf("%d storage reads by requests that joined a running fill, want none", got-gets)
		}
		close(adapter.release)
		for _, ch := range append(rest, first) {
			if r := receive(t, "a request", ch); r.err != nil || string(r.body) != "tarball-bytes" {
				t.Fatalf("body %q, err %v", r.body, r.err)
			}
		}
	})
	spoolLeft(t, gw, dir)
}

// A fill refused for want of room is not remembered: the next request tries
// again, and may find room.
func TestFill_AFillRefusedForRoomIsNotRemembered(t *testing.T) {
	gw, group, dir := fillGateway(t, newCommitStore(), WithSpoolBudget(1), WithSpoolWait(-1))
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes")}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(adapter.body)
	gw.directSlots = newTenantSlots(0) // nowhere else to put it

	noGoroutineLeak(t, group, func() {
		for range 3 {
			if r := receive(t, "a request", deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{})); !errors.Is(r.err, ErrSpoolFull) {
				t.Fatalf("err = %v, want ErrSpoolFull", r.err)
			}
		}
		if n := adapter.calls.Load(); n != 3 {
			t.Fatalf("upstream fetches = %d, want one per request", n)
		}
	})
	waitUntil(t, "the fills are forgotten", func() bool { return gw.fills.Len() == 0 })
	spoolLeft(t, gw, dir)
}

// A file that can never be held is refused for a minute without another
// attempt, each request told so at once.
func TestFill_AFileThatNeverFitsIsRemembered(t *testing.T) {
	gw, group, dir := fillGateway(t, newCommitStore(), WithSpoolBudget(1<<20))
	gw.Signatures = signature.New(nil)
	gw.Attestation = &countingGate{release: closedChan}
	adapter := &sizedAttestingAdapter{sizedAdapter: sizedAdapter{body: make([]byte, 2<<20)}}

	noGoroutineLeak(t, group, func() {
		for i := range 4 {
			r := receive(t, "a request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
			if !errors.Is(r.err, ErrSpoolFull) || (i > 0 && !HealthReported(r.err)) {
				t.Fatalf("request %d: err = %v, want ErrSpoolFull", i, r.err)
			}
		}
		if n := adapter.fetches.Load(); n != 1 {
			t.Fatalf("upstream fetches = %d, want 1 while the refusal is remembered", n)
		}
		if adapter.read.Load() != 0 {
			t.Fatal("bytes were read of a file that could never be held")
		}
	})
	gw.fills.DeleteFunc(func(string, *fillSession) bool { return true })
	spoolLeft(t, gw, dir)
}

// sizedAttestingAdapter is sizedAdapter with an attestation, so its checks
// read the file's bytes.
type sizedAttestingAdapter struct {
	sizedAdapter
	fetches atomic.Int32
}

func (a *sizedAttestingAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	a.fetches.Add(1)
	return a.sizedAdapter.Fetch(ctx, art)
}

func (a *sizedAttestingAdapter) HasAttestations(registry.Artifact) bool { return true }

func (a *sizedAttestingAdapter) VerifyAttestation(context.Context, registry.Artifact, registry.ContentFile) registry.Verification {
	return registry.Verification{State: registry.VerificationVerified}
}

// A failure that says nothing about the file is not remembered.
func TestFillFailedFor(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want time.Duration
	}{
		{"busy", &ErrUpstreamBusy{RetryAfter: time.Second}, 0},
		{"spool full", ErrSpoolFull, 0},
		{"never fits", errSpoolNeverFits, fillFailedNeverFor},
		{"too many parts", storageFailure("write", fmt.Errorf("part 10001: %w", storage.ErrInvalidPart)), fillFailedNeverFor},
		{"the upstream's 404", &registry.ErrUpstreamStatus{StatusCode: 404}, 0},
		{"an upstream error", errors.New("connection reset"), 0},
		{"stopped", ErrFillStopped, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fillFailedFor(tc.err); got != tc.want {
				t.Fatalf("fillFailedFor(%v) = %s, want %s", tc.err, got, tc.want)
			}
		})
	}
}
