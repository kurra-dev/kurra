package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/registry/apt"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/registry/composer"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// tailAdapter sends body all but its last hold bytes at once, then the rest
// once release is closed (nil sends it all at once). Each response states its
// length unless unsized is set, and the client checks the bytes when verifies
// is set.
type tailAdapter struct {
	body     []byte
	hold     int
	release  chan struct{}
	verifies bool
	unsized  bool
	calls    atomic.Int32
}

func (a *tailAdapter) Name() string { return "npm" }

func (a *tailAdapter) ClientVerifies(registry.Artifact) bool { return a.verifies }

func (a *tailAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	b := &tailBody{ctx: ctx, a: a}
	if a.unsized {
		return io.NopCloser(b), nil
	}
	return b, nil
}

type tailBody struct {
	ctx      context.Context
	a        *tailAdapter
	off      int
	released bool
}

func (b *tailBody) Read(p []byte) (int, error) {
	body := b.a.body
	if b.off == len(body) {
		return 0, io.EOF
	}
	end := len(body)
	if b.a.release != nil && !b.released {
		if b.off >= len(body)-b.a.hold {
			select {
			case <-b.a.release:
				b.released = true
			case <-b.ctx.Done():
				return 0, b.ctx.Err()
			}
		} else {
			end = len(body) - b.a.hold
		}
	}
	n := copy(p, body[b.off:end])
	b.off += n
	return n, nil
}

func (b *tailBody) Close() error { return nil }

func (b *tailBody) BodySize() int64 { return int64(len(b.a.body)) }

// describingTailAdapter is tailAdapter for a file whose own bytes state facts
// that are checked before it is served.
type describingTailAdapter struct{ *tailAdapter }

func (describingTailAdapter) DescribesContent(registry.Artifact) bool { return true }

func (describingTailAdapter) DescribeContent(context.Context, registry.Artifact, registry.ContentFile) (registry.PackageFacts, bool) {
	return registry.PackageFacts{SourceName: "src"}, true
}

// readUpTo reads rc until it has at least n bytes, failing t on an error.
func readUpTo(t *testing.T, rc io.Reader, n int) []byte {
	t.Helper()
	var out bytes.Buffer
	buf := make([]byte, 32<<10)
	for out.Len() < n {
		k, err := rc.Read(buf)
		out.Write(buf[:k])
		if err != nil {
			t.Fatalf("after %d bytes: %v", out.Len(), err)
		}
	}
	return out.Bytes()
}

// deliverTail delivers art and returns the delivery without reading it, or
// fails t if it does not return within a few seconds.
func deliverTail(t *testing.T, gw *Gateway, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (Delivery, error) {
	t.Helper()
	type res struct {
		d   Delivery
		err error
	}
	ch := make(chan res, 1)
	go func() {
		d, err := gw.Deliver(context.Background(), principal, art, adapter, opts)
		ch <- res{d, err}
	}()
	select {
	case r := <-ch:
		return r.d, r.err
	case <-time.After(5 * time.Second):
		t.Fatal("the delivery did not return while the fill ran")
		return Delivery{}, nil
	}
}

// notAnswered fails t if ch delivers within a moment.
func notAnswered(t *testing.T, what string, ch <-chan delivered) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("%s was answered before the commit: body %d bytes, err %v", what, len(r.body), r.err)
	case <-time.After(100 * time.Millisecond):
	}
}

// An eligible request gets the file's first bytes while the fill still runs,
// and the whole file once it has committed; a request for a range, an
// internal read and a fill of a file the client does not check all wait for
// the commit.
func TestTail_AnEligibleRequestReadsWhileTheFillRuns(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	body := fillOf(2 << 20)
	adapter := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)
	key := storageKey(robustnessPrincipal, art)

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, robustnessPrincipal, art, adapter, DeliverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !d.Tail || d.Hit || d.Info.Size != int64(len(body)) {
			t.Fatalf("delivery: tail=%v hit=%v size=%d, want a tail stating the file's size", d.Tail, d.Hit, d.Info.Size)
		}
		ranged := deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{NoTail: true})
		internal := make(chan delivered, 1)
		go func() {
			rc, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, art, adapter)
			if err != nil {
				internal <- delivered{err: err}
				return
			}
			defer func() { _ = rc.Close() }()
			b, err := io.ReadAll(rc)
			internal <- delivered{body: b, err: err}
		}()
		joined(t, gw, key, 3)

		head := readUpTo(t, d.Body, 512<<10)
		if !bytes.Equal(head, body[:len(head)]) {
			t.Fatal("the tail's first bytes differ from the file's")
		}
		if store.committed.Load() != 0 {
			t.Fatal("the file was committed before the upstream sent all of it")
		}
		notAnswered(t, "a request for a range", ranged)
		notAnswered(t, "an internal read", internal)

		close(adapter.release)
		rest, err := io.ReadAll(d.Body)
		if err != nil || !bytes.Equal(append(head, rest...), body) {
			t.Fatalf("the tail read %d bytes, err %v; want the whole file", len(head)+len(rest), err)
		}
		_ = d.Body.Close()
		for what, ch := range map[string]<-chan delivered{"the range request": ranged, "the internal read": internal} {
			if r := receive(t, what, ch); r.err != nil || r.d.Tail || !bytes.Equal(r.body, body) {
				t.Fatalf("%s: tail=%v %d bytes, err %v; want the committed file", what, r.d.Tail, len(r.body), r.err)
			}
		}
	})
	if adapter.calls.Load() != 1 || store.committed.Load() != 1 {
		t.Fatalf("fetches=%d commits=%d, want one of each", adapter.calls.Load(), store.committed.Load())
	}
	spoolLeft(t, gw, dir)

	// A file whose client does not check it waits for its commit.
	unchecked := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{})}
	other := art
	other.Name, other.Path = "other", "other-1.0.0.tgz"
	ch := deliverAsync(context.Background(), gw, other, unchecked, DeliverOptions{})
	notAnswered(t, "a request whose client does not check the file", ch)
	close(unchecked.release)
	if r := receive(t, "the request", ch); r.err != nil || r.d.Tail || !bytes.Equal(r.body, body) {
		t.Fatalf("tail=%v %d bytes, err %v; want the committed file", r.d.Tail, len(r.body), r.err)
	}
}

// A request that resumes from an offset waits for the commit too.
func TestTail_AnOffsetRequestWaitsForTheCommit(t *testing.T) {
	gw, _, _ := fillGateway(t, newCommitStore())
	body := fillOf(1 << 20)
	adapter := &tailAdapter{body: body, hold: 512 << 10, release: make(chan struct{}), verifies: true}
	ch := deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{Offset: 100})
	notAnswered(t, "a request from an offset", ch)
	close(adapter.release)
	if r := receive(t, "the request", ch); r.err != nil || r.d.Tail {
		t.Fatalf("tail=%v err=%v, want the committed file", r.d.Tail, r.err)
	}
}

// A file whose own bytes are read for facts, or of unknown size, is never
// tailed.
func TestTail_AContentGateOrAnUnknownSizeWaitsForTheCommit(t *testing.T) {
	body := fillOf(1 << 20)
	cases := map[string]func() (registry.Adapter, chan struct{}){
		"content facts": func() (registry.Adapter, chan struct{}) {
			a := &tailAdapter{body: body, hold: 512 << 10, release: make(chan struct{}), verifies: true}
			return describingTailAdapter{a}, a.release
		},
		"unknown size": func() (registry.Adapter, chan struct{}) {
			a := &tailAdapter{body: body, hold: 512 << 10, release: make(chan struct{}), verifies: true, unsized: true}
			return a, a.release
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			gw, _, _ := fillGateway(t, newCommitStore())
			adapter, release := mk()
			ch := deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})
			notAnswered(t, "the request", ch)
			s, ok := gw.fills.Load(storageKey(robustnessPrincipal, fillArtifact))
			if !ok {
				t.Fatal("no fill")
			}
			select {
			case <-s.tailCh:
			default:
				t.Fatal("the fill did not say it has no tail")
			}
			close(release)
			if r := receive(t, "the request", ch); r.err != nil || r.d.Tail || !bytes.Equal(r.body, body) {
				t.Fatalf("tail=%v %d bytes, err %v; want the committed file", r.d.Tail, len(r.body), r.err)
			}
		})
	}
}

// A file of unknown size, or one that fits in the spool's memory, is never
// pinned.
func TestTail_OnlyAKnownSizeOverTheMemoryBufferIsPinned(t *testing.T) {
	gw, _, _ := fillGateway(t, newCommitStore())
	adapter := &tailAdapter{verifies: true}
	ctx := context.Background()
	for _, size := range []int64{-1, 0, spoolBufferBytes} {
		if gw.mayTail(ctx, robustnessPrincipal, "k", fillArtifact, adapter, size) {
			t.Fatalf("size %d may be tailed", size)
		}
	}
	if !gw.mayTail(ctx, robustnessPrincipal, "k", fillArtifact, adapter, spoolBufferBytes+1) {
		t.Fatal("a known size over the buffer may not be tailed")
	}
}

// A require signature policy keeps the file from being tailed; a check of
// kurra's own that only refuses a file failing it does not.
func TestTail_ARequirePolicyRulesTheTailOut(t *testing.T) {
	for _, on := range []bool{false, true} {
		gw, _, _ := fillGateway(t, newCommitStore())
		gw.Signatures = signature.New(nil)
		gw.Signature = lookupSignatureChecker{on: on}
		adapter := verifyingTailAdapter{&tailAdapter{verifies: true}}
		if got := gw.mayTail(context.Background(), robustnessPrincipal, "k", fillArtifact, adapter, 1<<20); got == on {
			t.Fatalf("policy in force %v: may tail = %v", on, got)
		}
	}
}

// verifyingTailAdapter is tailAdapter with a content check of kurra's own.
type verifyingTailAdapter struct{ *tailAdapter }

func (verifyingTailAdapter) VerifiesContent(registry.Artifact) bool { return true }
func (verifyingTailAdapter) VerificationScheme() string             { return registry.SchemeChecksumDatabase }
func (verifyingTailAdapter) VerifyContent(context.Context, registry.Artifact, registry.ContentFile) registry.Verification {
	return registry.Verification{State: registry.VerificationVerified}
}

// A failed check at the end aborts every tail short of the file's length,
// with the check's error, commits nothing, and leaves the next fill of the
// file with no tail. A tail that had read nothing gets no byte at all.
func TestTail_AFailedCheckAbortsEveryTail(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	body := fillOf(2 << 20)
	adapter := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest([]byte("other bytes"))
	key := storageKey(robustnessPrincipal, art)

	const tails = 20
	noGoroutineLeak(t, group, func() {
		deliveries := make([]Delivery, tails)
		for i := range deliveries {
			d, err := deliverTail(t, gw, robustnessPrincipal, art, adapter, DeliverOptions{})
			if err != nil || !d.Tail {
				t.Fatalf("request %d: tail=%v err=%v", i, d.Tail, err)
			}
			deliveries[i] = d
		}
		// All but the last read what has arrived; the last reads nothing yet.
		var wg sync.WaitGroup
		got := make([]int, tails)
		errs := make([]error, tails)
		for i := range tails - 1 {
			readUpTo(t, deliveries[i].Body, 256<<10)
			wg.Go(func() {
				n, err := io.Copy(io.Discard, deliveries[i].Body)
				got[i], errs[i] = int(n)+256<<10, err
			})
		}
		close(adapter.release)
		wg.Wait()
		waitUntil(t, "the fill ends", func() bool {
			_, ok := gw.fills.Load(key)
			return !ok
		})
		buf := make([]byte, 1)
		n, err := deliveries[tails-1].Body.Read(buf)
		got[tails-1], errs[tails-1] = n, err
		for i := range tails {
			if !errors.Is(errs[i], ErrIntegrity) || got[i] >= len(body) {
				t.Fatalf("tail %d: read %d of %d bytes, err %v; want the integrity refusal short of the file", i, got[i], len(body), errs[i])
			}
			if n, err := deliveries[i].Body.Read(buf); n != 0 || !errors.Is(err, ErrIntegrity) {
				t.Fatalf("tail %d after the abort: read %d, err %v", i, n, err)
			}
			_ = deliveries[i].Body.Close()
		}
		if got[tails-1] != 0 {
			t.Fatalf("a tail that had read nothing got %d byte(s) of the refused file", got[tails-1])
		}
	})
	if store.Len() != 0 || store.committed.Load() != 0 {
		t.Fatalf("objects=%d commits=%d, want nothing stored", store.Len(), store.committed.Load())
	}
	spoolLeft(t, gw, dir)
	if !gw.tailOff(key) {
		t.Fatal("the failed pinned fill left the next fill a tail")
	}

	// The next fill of the file has no tail: it is served only once
	// committed, and is committed.
	good := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}
	art.ExpectedSHA256 = hexDigest(body)
	ch := deliverAsync(context.Background(), gw, art, good, DeliverOptions{})
	notAnswered(t, "the next fill's request", ch)
	close(good.release)
	if r := receive(t, "the next fill's request", ch); r.err != nil || r.d.Tail || !bytes.Equal(r.body, body) {
		t.Fatalf("tail=%v %d bytes, err %v; want the committed file", r.d.Tail, len(r.body), r.err)
	}
	spoolLeft(t, gw, dir)
}

// slowAbortStore is a commitStore whose aborts wait for abortGate.
type slowAbortStore struct {
	*commitStore
	aborting  chan struct{} // closed when an abort starts
	abortGate chan struct{}
}

func (s *slowAbortStore) Begin(ctx context.Context, key string, size int64) (storage.PendingObject, error) {
	p, err := s.commitStore.Begin(ctx, key, size)
	if err != nil {
		return nil, err
	}
	return &slowAbortPending{PendingObject: p, s: s}, nil
}

type slowAbortPending struct {
	storage.PendingObject
	s *slowAbortStore
}

func (p *slowAbortPending) Abort(ctx context.Context) error {
	close(p.s.aborting)
	select {
	case <-p.s.abortGate:
	case <-ctx.Done():
	}
	return p.PendingObject.Abort(ctx)
}

// A failed check stops the tails at once, while the upload is still being
// aborted, and a request arriving then gets no tail but the failure.
func TestTail_AFailedCheckStopsTheTailsBeforeTheUploadIsAborted(t *testing.T) {
	store := &slowAbortStore{commitStore: newCommitStore(), aborting: make(chan struct{}), abortGate: make(chan struct{})}
	gw, group, dir := fillGateway(t, store)
	body := fillOf(2 << 20)
	adapter := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest([]byte("other bytes"))

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, robustnessPrincipal, art, adapter, DeliverOptions{})
		if err != nil || !d.Tail {
			t.Fatalf("tail=%v err=%v", d.Tail, err)
		}
		readUpTo(t, d.Body, 256<<10)
		close(adapter.release)
		<-store.aborting
		if _, err := io.Copy(io.Discard, d.Body); !errors.Is(err, ErrIntegrity) {
			t.Fatalf("err = %v while the upload is aborted, want the integrity refusal", err)
		}
		_ = d.Body.Close()
		late := deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{})
		notAnswered(t, "a request arriving while the upload is aborted", late)
		close(store.abortGate)
		if r := receive(t, "the late request", late); !errors.Is(r.err, ErrIntegrity) || r.d.Body != nil {
			t.Fatalf("late request: tail=%v err=%v, want the refusal and no body", r.d.Tail, r.err)
		}
	})
	spoolLeft(t, gw, dir)
}

// The memo that a pinned fill failed lasts tailOffFor, then fills are tailed
// again.
func TestTail_TheMemoEnds(t *testing.T) {
	gw, _, _ := fillGateway(t, newCommitStore())
	adapter := &tailAdapter{verifies: true}
	ctx := context.Background()
	gw.turnTailOff("k")
	if gw.mayTail(ctx, robustnessPrincipal, "k", fillArtifact, adapter, 1<<20) {
		t.Fatal("a key whose pinned fill failed may be tailed")
	}
	if !gw.mayTail(ctx, robustnessPrincipal, "other", fillArtifact, adapter, 1<<20) {
		t.Fatal("the memo of one key held another back")
	}
	gw.tailOffUntil.Store("k", time.Now().Add(-time.Second))
	if !gw.mayTail(ctx, robustnessPrincipal, "k", fillArtifact, adapter, 1<<20) {
		t.Fatal("a memo that has run out still holds the tail back")
	}
}

// A fill that ends without storing the file after its checks passed (here,
// its commit fails) aborts a tail waiting for the last byte, which it holds
// back until the commit, rather than leaving it blocked.
func TestTail_AFillThatEndsWithoutStoringAbortsAWaitingTail(t *testing.T) {
	store := newCommitStore()
	store.commitErr = errors.New("commit refused")
	store.commitGate, store.committing = make(chan struct{}), make(chan struct{})
	gw, group, dir := fillGateway(t, store)
	body := fillOf(1 << 20)
	adapter := &tailAdapter{body: body, verifies: true}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, robustnessPrincipal, art, adapter, DeliverOptions{})
		if err != nil || !d.Tail {
			t.Fatalf("tail=%v err=%v", d.Tail, err)
		}
		<-store.committing
		if got := readUpTo(t, d.Body, len(body)-1); len(got) != len(body)-1 {
			t.Fatalf("read %d bytes before the commit, want all but the last", len(got))
		}
		done := make(chan error, 1)
		go func() {
			_, err := d.Body.Read(make([]byte, 1))
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("the last byte was read before the commit: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		close(store.commitGate)
		select {
		case err := <-done:
			if !errors.Is(err, ErrStorageWrite) {
				t.Fatalf("err = %v, want the commit's failure", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a tail waiting for the last byte was not aborted")
		}
		_ = d.Body.Close()
	})
	spoolLeft(t, gw, dir)
}

// A tail that does not read does not slow the fill: it commits at the
// upstream's pace, and the tail then reads the whole file.
func TestTail_ASlowTailDoesNotSlowTheFill(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	body := fillOf(4 << 20)
	adapter := &tailAdapter{body: body, hold: 3 << 20, release: make(chan struct{}), verifies: true}

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
		if err != nil || !d.Tail {
			t.Fatalf("tail=%v err=%v", d.Tail, err)
		}
		close(adapter.release)
		waitUntil(t, "the fill commits", func() bool { return store.committed.Load() == 1 })
		got, err := io.ReadAll(d.Body)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("read %d bytes, err %v; want the whole file", len(got), err)
		}
		_ = d.Body.Close()
	})
	spoolLeft(t, gw, dir)
}

// A tail still reading a while after the commit reads the rest from storage,
// from where it was, and the spool is given back without waiting for it.
func TestTail_ATailStillReadingAfterTheCommitMovesToStorage(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	gw.spoolServeFor = 30 * time.Millisecond
	body := fillOf(2 << 20)
	adapter := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
		if err != nil || !d.Tail {
			t.Fatalf("tail=%v err=%v", d.Tail, err)
		}
		head := readUpTo(t, d.Body, 256<<10)
		close(adapter.release)
		waitUntil(t, "the fill ends", func() bool {
			s, ok := gw.fills.Load(storageKey(robustnessPrincipal, fillArtifact))
			return ok && s.committed()
		})
		time.Sleep(50 * time.Millisecond)
		rest, err := io.ReadAll(d.Body)
		if err != nil || !bytes.Equal(append(head, rest...), body) {
			t.Fatalf("read %d bytes, err %v; want the whole file", len(head)+len(rest), err)
		}
		if r := d.Body.(*tailReader); r.rc == nil {
			t.Fatal("the tail never moved to storage")
		}
		if n := gw.spoolBudget.inUse() + gw.serveBudget.inUse(); n != 0 {
			t.Fatalf("the moved tail still holds %d of the spool", n)
		}
		_ = d.Body.Close()
	})
	spoolLeft(t, gw, dir)
}

// An eligible fill that finds no room on the spool within its wait goes to
// storage from memory, says it has no tail before its first byte, and its
// requests wait for the commit.
func TestTail_NoSpoolRoomSendsTheFillToStorageAndItsRequestsWait(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store, WithSpoolBudget(8<<20), WithSpoolWait(50*time.Millisecond))
	body := fillOf(2 << 20)
	adapter := &tailAdapter{body: body, hold: 1 << 20, release: make(chan struct{}), verifies: true}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)
	if !gw.spoolBudget.reserve(7 << 20) {
		t.Fatal("could not take the spool")
	}

	noGoroutineLeak(t, group, func() {
		ch := deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{})
		key := storageKey(robustnessPrincipal, art)
		waitUntil(t, "the fill says it has no tail", func() bool {
			s, ok := gw.fills.Load(key)
			if !ok {
				return false
			}
			select {
			case <-s.tailCh:
				return true
			default:
				return false
			}
		})
		notAnswered(t, "the request", ch)
		close(adapter.release)
		if r := receive(t, "the request", ch); r.err != nil || r.d.Tail || !bytes.Equal(r.body, body) {
			t.Fatalf("tail=%v %d bytes, err %v; want the committed file", r.d.Tail, len(r.body), r.err)
		}
	})
	gw.spoolBudget.release(7 << 20)
	spoolLeft(t, gw, dir)
}

// userBlocklist refuses every artifact for one user.
type userBlocklist struct{ user string }

func (b userBlocklist) Check(_ context.Context, principal auth.Principal, _ registry.Artifact) (policy.Verdict, error) {
	if principal.UserID == b.user {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"not for this user"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// Each request runs the controls on the file's name for its own principal
// before its first byte, so a refused request gets none while another tails.
func TestTail_EachTailRunsItsOwnNameGates(t *testing.T) {
	gw, group, _ := fillGateway(t, newCommitStore())
	gw.Blocklist = userBlocklist{user: "refused"}
	body := fillOf(1 << 20)
	adapter := &tailAdapter{body: body, hold: 512 << 10, release: make(chan struct{}), verifies: true}
	allowed := auth.Principal{TenantID: robustnessPrincipal.TenantID, UserID: "allowed"}
	refused := auth.Principal{TenantID: robustnessPrincipal.TenantID, UserID: "refused"}

	noGoroutineLeak(t, group, func() {
		d, err := deliverTail(t, gw, allowed, fillArtifact, adapter, DeliverOptions{})
		if err != nil || !d.Tail {
			t.Fatalf("allowed: tail=%v err=%v", d.Tail, err)
		}
		var blocked *ErrArtifactBlocked
		if r, err := deliverTail(t, gw, refused, fillArtifact, adapter, DeliverOptions{}); !errors.As(err, &blocked) || r.Body != nil {
			t.Fatalf("refused: body=%v err=%v, want the blocklist's refusal and no body", r.Body != nil, err)
		}
		close(adapter.release)
		if got, err := io.ReadAll(d.Body); err != nil || !bytes.Equal(got, body) {
			t.Fatalf("allowed: read %d bytes, err %v", len(got), err)
		}
		_ = d.Body.Close()
	})
}

// Each ecosystem's adapter says its client checks the files the eligibility
// list names, and only those.
func TestTail_EachEcosystemFollowsTheEligibilityList(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	gw, _, _ := fillGateway(t, newCommitStore())
	cases := []struct {
		name    string
		adapter registry.Adapter
		art     registry.Artifact
		want    bool
	}{
		{"oci blob by digest", oci.New("docker", "https://registry-1.docker.io"), registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:" + sha, ExpectedSHA256: sha}, true},
		{"oci manifest by digest", oci.New("docker", "https://registry-1.docker.io"), registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/sha256:" + sha, ExpectedSHA256: sha}, false},
		{"oci blob without a digest", oci.New("docker", "https://registry-1.docker.io"), registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/latest"}, false},
		{"apt by-hash index", apt.New("http://deb.debian.org/debian"), registry.Artifact{Ecosystem: "apt", Path: "dists/bookworm/main/binary-amd64/by-hash/SHA256/" + sha, ExpectedSHA256: sha}, true},
		{"apt package", apt.New("http://deb.debian.org/debian"), registry.Artifact{Ecosystem: "apt", Path: "pool/main/c/curl/curl_7.88.1_amd64.deb", ExpectedSHA256: sha}, false},
		{"npm tarball with integrity", npm.New(), registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.3.0.tgz", ExpectedSHA512: sha + sha}, true},
		{"npm tarball without integrity", npm.New(), registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.3.0.tgz"}, false},
		{"pypi file with a hash", pypi.New(), registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "https/files.pythonhosted.org/packages/ab/cd/requests-2.0-py3-none-any.whl", ExpectedSHA256: sha}, true},
		{"pypi file without a hash", pypi.New(), registry.Artifact{Ecosystem: "pypi", Name: "requests", Path: "https/files.pythonhosted.org/packages/ab/cd/requests-2.0-py3-none-any.whl"}, false},
		{"cargo crate", cargo.New(), registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.0", Path: "serde-1.0.0.crate", ExpectedSHA256: sha}, true},
		{"cargo crate without a cksum", cargo.New(), registry.Artifact{Ecosystem: "cargo", Name: "serde", Version: "1.0.0", Path: "serde-1.0.0.crate"}, false},
		{"go module zip", gomod.New(), registry.Artifact{Ecosystem: "go", Name: "golang.org/x/text", Version: "v0.3.0", Path: "zip"}, true},
		{"go module go.mod", gomod.New(), registry.Artifact{Ecosystem: "go", Name: "golang.org/x/text", Version: "v0.3.0", Path: "mod"}, false},
		{"terraform provider archive", terraform.New(), registry.Artifact{Ecosystem: "terraform", Name: "providers/hashicorp/aws", Version: "5.0.0", Platform: "linux_amd64", Path: "https://releases.hashicorp.com/terraform-provider-aws/5.0.0/terraform-provider-aws_5.0.0_linux_amd64.zip"}, true},
		{"terraform module archive", terraform.New(), registry.Artifact{Ecosystem: "terraform", Name: "modules/hashicorp/consul/aws", Version: "0.1.0", Path: "https://example.com/consul.tar.gz"}, false},
		{"maven jar with its checksum", maven.New(), registry.Artifact{Ecosystem: "maven", Name: "org.acme:lib", Version: "1.0", Path: "org/acme/lib/1.0/lib-1.0.jar", ExpectedSHA256: sha}, false},
		{"nuget package", nuget.New(), registry.Artifact{Ecosystem: "nuget", Name: "newtonsoft.json", Version: "13.0.1", Path: "newtonsoft.json.13.0.1.nupkg", ExpectedSHA512: sha + sha}, false},
		{"rubygems gem", rubygems.New(), registry.Artifact{Ecosystem: "rubygems", Name: "rails", Path: "rails-7.0.0.gem", ExpectedSHA256: sha}, false},
		{"rpm package", rpm.New("https://mirror.example/fedora"), registry.Artifact{Ecosystem: "rpm", Path: "Packages/c/curl-8.0-1.x86_64.rpm", ExpectedSHA256: sha}, false},
		{"apk package", apk.NewForUpstream("https://dl-cdn.alpinelinux.org/alpine", nil), registry.Artifact{Ecosystem: "apk", Path: "v3.19/main/x86_64/curl-8.5.0-r0.apk", ExpectedSHA256: sha}, false},
		{"composer dist", composer.NewForUpstream("https://repo.packagist.org", nil), registry.Artifact{Ecosystem: "composer", Name: "monolog/monolog", Path: "dist.zip", ExpectedSHA256: sha}, false},
		{"helm chart", helmrepo.NewForUpstream("https://charts.example", nil), registry.Artifact{Ecosystem: "helm", Name: "nginx", Path: "nginx-1.0.0.tgz", ExpectedSHA256: sha}, false},
	}
	for _, tc := range cases {
		if got := gw.mayTail(context.Background(), robustnessPrincipal, tc.name, tc.art, tc.adapter, 1<<20); got != tc.want {
			t.Errorf("%s: may tail = %v, want %v", tc.name, got, tc.want)
		}
	}
}
