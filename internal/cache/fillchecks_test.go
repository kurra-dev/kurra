package cache

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// countingGate is an attestation check that counts the fills inside it and
// holds them until release is closed.
type countingGate struct {
	inside  atomic.Int32
	release chan struct{}
}

func (g *countingGate) CheckAttestation(context.Context, auth.Principal, registry.Artifact, AttestationLookup) (SignatureVerdict, error) {
	g.inside.Add(1)
	defer g.inside.Add(-1)
	<-g.release
	return SignatureVerdict{}, nil
}

// Once their files have arrived, only so many fills are checked at once; the
// rest wait their turn, and every one is stored.
func TestFill_OnlySoManyFillsAreCheckedAtOnce(t *testing.T) {
	gw, group, dir := fillGateway(t, newCommitStore(), WithFillChecks(2))
	gate := &countingGate{release: make(chan struct{})}
	gw.Signatures = signature.New(nil)
	gw.Attestation = gate

	noGoroutineLeak(t, group, func() {
		var dones []<-chan delivered
		for i := range 5 {
			art := fillArtifact
			art.Name, art.Path = fmt.Sprintf("pkg%d", i), fmt.Sprintf("pkg%d-1.0.0.tgz", i)
			adapter := &attestingAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: "bytes"}, has: true, state: registry.VerificationVerified}
			dones = append(dones, deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{}))
		}
		waitUntil(t, "two fills are checked", func() bool { return gate.inside.Load() == 2 })
		time.Sleep(50 * time.Millisecond)
		if n := gate.inside.Load(); n != 2 {
			t.Fatalf("%d fills checked at once, want 2", n)
		}
		close(gate.release)
		for _, ch := range dones {
			if r := receive(t, "a request", ch); r.err != nil {
				t.Fatal(r.err)
			}
		}
	})
	spoolLeft(t, gw, dir)
}

// blockingRecorder is a catalog whose RecordCache waits for its context.
type blockingRecorder struct{ calls atomic.Int32 }

func (r *blockingRecorder) RecordCache(ctx context.Context, _, _ string, _ registry.Artifact, _ int64, _, _, _ string) error {
	r.calls.Add(1)
	<-ctx.Done()
	return ctx.Err()
}

func (r *blockingRecorder) RecordAccess(context.Context, string) error { return nil }

// A catalog that does not answer holds the requests waiting on a fill only
// until the records' deadline; the file is served all the same.
func TestFill_TheRecordsAfterACommitHaveADeadline(t *testing.T) {
	gw, group, dir := fillGateway(t, newCommitStore())
	rec := &blockingRecorder{}
	gw.Catalog = rec
	gw.recordTimeout = 50 * time.Millisecond
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes")}

	noGoroutineLeak(t, group, func() {
		start := time.Now()
		r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
		if r.err != nil || string(r.body) != "tarball-bytes" {
			t.Fatalf("body %q, err %v", r.body, r.err)
		}
		if waited := time.Since(start); waited > 2*time.Second {
			t.Fatalf("served after %s, want soon after the 50ms deadline", waited)
		}
		if rec.calls.Load() != 1 {
			t.Fatalf("RecordCache calls = %d", rec.calls.Load())
		}
	})
	spoolLeft(t, gw, dir)
}

// A fill waiting its turn to be checked stops with its context.
func TestFill_ATurnToBeCheckedEndsWithItsContext(t *testing.T) {
	gw := New(nil, WithFillChecks(1))
	release, err := gw.takeCheckSlot(context.Background(), "t")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := gw.takeCheckSlot(ctx, "t"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the context's", err)
	}
	release()
	if gw.checkSlots.inUse() != 0 {
		t.Fatal("a slot is still held")
	}
}
