package cache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// heldBodyAdapter sends body, holding its last byte until release is closed
// (nil sends it at once), and counts its fetches.
type heldBodyAdapter struct {
	body    []byte
	release chan struct{}
	calls   atomic.Int32
	// fetchErr, when set, fails every fetch once release is closed.
	fetchErr error
}

func (a *heldBodyAdapter) Name() string { return "npm" }

func (a *heldBodyAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	if a.fetchErr != nil {
		select {
		case <-a.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, a.fetchErr
	}
	return io.NopCloser(&lastByteBody{ctx: ctx, a: a}), nil
}

type lastByteBody struct {
	ctx context.Context
	a   *heldBodyAdapter
	off int
}

func (b *lastByteBody) Read(p []byte) (int, error) {
	last := len(b.a.body) - 1
	switch {
	case b.off > last:
		return 0, io.EOF
	case b.off < last:
		n := copy(p, b.a.body[b.off:last])
		b.off += n
		return n, nil
	}
	if b.a.release != nil {
		select {
		case <-b.a.release:
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
	}
	p[0] = b.a.body[last]
	b.off++
	return 1, nil
}

// checkingAdapter is heldBodyAdapter with a check that reads the file from
// disk: it describes every file, holding the check until checked is closed
// when that is set, and records whether it ran.
type checkingAdapter struct {
	*heldBodyAdapter
	checking  chan struct{} // closed when the check starts
	checked   chan struct{}
	described atomic.Int32
	once      sync.Once
}

func (a *checkingAdapter) DescribesContent(registry.Artifact) bool { return true }

func (a *checkingAdapter) DescribeContent(ctx context.Context, _ registry.Artifact, content registry.ContentFile) (registry.PackageFacts, bool) {
	a.described.Add(1)
	if a.checking != nil {
		a.once.Do(func() { close(a.checking) })
	}
	if a.checked != nil {
		select {
		case <-a.checked:
		case <-ctx.Done():
		}
	}
	b, err := os.ReadFile(content.Path)
	return registry.PackageFacts{SourceName: "src"}, err == nil && bytes.Equal(b, a.body)
}

// commitStore is a memstore whose pending objects are counted, and whose
// Commit can be made to fail, or to wait on commitGate.
type commitStore struct {
	*memstore.Store
	// partStall makes every Part wait for its context to end.
	partStall  bool
	commitErr  error
	commitGate chan struct{}
	committing chan struct{} // closed when a Commit starts
	once       sync.Once

	begun, aborted, committed atomic.Int32
}

func newCommitStore() *commitStore { return &commitStore{Store: memstore.New()} }

func (s *commitStore) Begin(ctx context.Context, key string, size int64) (storage.PendingObject, error) {
	p, err := s.Store.Begin(ctx, key, size)
	if err != nil {
		return nil, err
	}
	s.begun.Add(1)
	return &countedPending{PendingObject: p, s: s}, nil
}

type countedPending struct {
	storage.PendingObject
	s *commitStore
}

func (p *countedPending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	if p.s.partStall {
		<-ctx.Done()
		return ctx.Err()
	}
	return p.PendingObject.Part(ctx, n, r, size)
}

func (p *countedPending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	if p.s.committing != nil {
		p.s.once.Do(func() { close(p.s.committing) })
	}
	if p.s.commitGate != nil {
		select {
		case <-p.s.commitGate:
		case <-ctx.Done():
			return storage.ObjectInfo{}, ctx.Err()
		}
	}
	if p.s.commitErr != nil {
		return storage.ObjectInfo{}, p.s.commitErr
	}
	info, err := p.PendingObject.Commit(ctx, parts)
	if err == nil {
		p.s.committed.Add(1)
	}
	return info, err
}

func (p *countedPending) Abort(ctx context.Context) error {
	p.s.aborted.Add(1)
	return p.PendingObject.Abort(ctx)
}

// fillGateway is a gateway over store whose fills run on a group the test can
// wait for, spooling in a directory of their own.
func fillGateway(t *testing.T, store storage.Store, opts ...Option) (*Gateway, *safego.Group, string) {
	t.Helper()
	dir := t.TempDir()
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	opts = append([]Option{WithUpstreamRateLimit(0, 0), WithGoroutines(group), WithSpoolDir(dir)}, opts...)
	return New(storagetest.Shared{Store: store}, opts...), group, dir
}

// spoolLeft fails t unless dir is empty and gw's spool budget holds nothing.
func spoolLeft(t *testing.T, gw *Gateway, dir string) {
	t.Helper()
	waitUntil(t, "the spool is given back", func() bool {
		return gw.spoolBudget.inUse() == 0 && gw.serveBudget.inUse() == 0 && gw.spoolServing.Load() == 0
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the spool directory still holds %d file(s)", len(entries))
	}
}

// joined waits until n requests have subscribed to key's fill.
func joined(t *testing.T, gw *Gateway, key string, n int) {
	t.Helper()
	waitUntil(t, "the requests join the fill", func() bool {
		s, ok := gw.fills.Load(key)
		if !ok {
			return false
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.joined >= n
	})
}

type delivered struct {
	d    Delivery
	body []byte
	err  error
}

// deliverAsync delivers art and reads the body to its end.
func deliverAsync(ctx context.Context, gw *Gateway, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) <-chan delivered {
	out := make(chan delivered, 1)
	go func() {
		d, err := gw.Deliver(ctx, robustnessPrincipal, art, adapter, opts)
		if err != nil || d.Body == nil {
			out <- delivered{d: d, err: err}
			return
		}
		defer func() { _ = d.Body.Close() }()
		b, err := io.ReadAll(d.Body)
		out <- delivered{d: d, body: b, err: err}
	}()
	return out
}

func receive(t *testing.T, what string, ch <-chan delivered) delivered {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return", what)
		return delivered{}
	}
}

func hexDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var fillArtifact = registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

// A refusal at the end of the file reaches every request waiting on the fill,
// from one upstream call, and leaves nothing in storage or on local disk.
func TestFill_ARefusalAtTheEndReachesEverySubscriberAndStoresNothing(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest([]byte("other bytes"))
	key := storageKey(robustnessPrincipal, art)

	const subscribers = 50
	noGoroutineLeak(t, group, func() {
		results := make([]<-chan delivered, subscribers)
		for i := range results {
			results[i] = deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{})
		}
		joined(t, gw, key, subscribers)
		close(adapter.release)
		for i, ch := range results {
			if r := receive(t, "a subscriber", ch); !errors.Is(r.err, ErrIntegrity) || len(r.body) != 0 {
				t.Fatalf("subscriber %d: body=%q err=%v, want the integrity refusal and no bytes", i, r.body, r.err)
			}
		}
	})
	if n := adapter.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
	if store.Len() != 0 || store.committed.Load() != 0 || store.aborted.Load() != 1 {
		t.Fatalf("objects=%d committed=%d aborted=%d, want nothing stored and the upload aborted", store.Len(), store.committed.Load(), store.aborted.Load())
	}
	if _, ok := gw.fills.Load(key); ok {
		t.Fatal("a refused fill still holds its key")
	}
	spoolLeft(t, gw, dir)
}

// Nothing is readable at the key, and no request is answered, until the
// commit returns.
func TestFill_NothingIsReadableBeforeTheCommit(t *testing.T) {
	store := newCommitStore()
	store.commitGate, store.committing = make(chan struct{}), make(chan struct{})
	gw, group, dir := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes")}
	key := storageKey(robustnessPrincipal, fillArtifact)

	noGoroutineLeak(t, group, func() {
		ch := deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})
		<-store.committing
		if _, err := store.Get(context.Background(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get before the commit = %v, want not found", err)
		}
		select {
		case r := <-ch:
			t.Fatalf("a request was answered before the commit: %+v", r)
		case <-time.After(50 * time.Millisecond):
		}
		close(store.commitGate)
		if r := receive(t, "the request", ch); r.err != nil || string(r.body) != "tarball-bytes" {
			t.Fatalf("after the commit: body=%q err=%v", r.body, r.err)
		}
	})
	spoolLeft(t, gw, dir)
}

// A file that fits in the spool's memory is never written to disk unless a
// check reads it from there; a larger one is.
func TestFill_ASmallFileStaysInMemory(t *testing.T) {
	small := []byte("tarball-bytes")
	large := bytes.Repeat([]byte("x"), spoolBufferBytes+1)
	cases := []struct {
		name    string
		adapter registry.Adapter
		body    []byte
		onDisk  bool
	}{
		{"small, checked by its digest", &heldBodyAdapter{body: small}, small, false},
		{"small, read by a check", &checkingAdapter{heldBodyAdapter: &heldBodyAdapter{body: small}}, small, true},
		{"larger than the buffer", &heldBodyAdapter{body: large}, large, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newCommitStore()
			store.commitGate, store.committing = make(chan struct{}), make(chan struct{})
			gw, group, dir := fillGateway(t, store)
			noGoroutineLeak(t, group, func() {
				ch := deliverAsync(context.Background(), gw, fillArtifact, tc.adapter, DeliverOptions{})
				<-store.committing
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) > 1 || (len(entries) == 1) != tc.onDisk {
					t.Fatalf("%d spool file(s) before the commit, want on disk = %v", len(entries), tc.onDisk)
				}
				close(store.commitGate)
				if r := receive(t, "the request", ch); r.err != nil || !bytes.Equal(r.body, tc.body) {
					t.Fatalf("got %d bytes, err %v", len(r.body), r.err)
				}
			})
			spoolLeft(t, gw, dir)
		})
	}
}

// A commit that fails fails every request with a storage write error, aborts
// the upload, leaves nothing readable, and releases the lease as a failure.
func TestFill_ACommitFailureFailsEveryRequestAndLeavesNothing(t *testing.T) {
	store := newCommitStore()
	store.commitErr = errDiskFull
	leaser := newMemLeaser()
	gw, group, dir := fillGateway(t, store)
	gw.Leaser, gw.leasePoll = leaser, 5*time.Millisecond
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	key := storageKey(robustnessPrincipal, fillArtifact)

	noGoroutineLeak(t, group, func() {
		results := make([]<-chan delivered, 5)
		for i := range results {
			results[i] = deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})
		}
		joined(t, gw, key, len(results))
		close(adapter.release)
		for i, ch := range results {
			if r := receive(t, "a request", ch); !errors.Is(r.err, ErrStorageWrite) || !errors.Is(r.err, errDiskFull) {
				t.Fatalf("request %d: err=%v, want the failed write", i, r.err)
			}
		}
	})
	if store.aborted.Load() != 1 || store.Len() != 0 {
		t.Fatalf("aborted=%d objects=%d, want the upload aborted and nothing stored", store.aborted.Load(), store.Len())
	}
	if _, err := store.Get(context.Background(), key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get after the failed commit = %v, want not found", err)
	}
	leaser.mu.Lock()
	for holder, o := range leaser.outcomes {
		if o.Status != OutcomeFailed {
			t.Errorf("%s released with %q, want %q", holder, o.Status, OutcomeFailed)
		}
	}
	leaser.mu.Unlock()
	spoolLeft(t, gw, dir)
}

// A part storage stops taking is abandoned at the write stall timeout: the
// fill fails as a storage write, and the upload is aborted.
func TestFill_AStalledPartIsAbandoned(t *testing.T) {
	store := newCommitStore()
	store.partStall = true
	gw, group, dir := fillGateway(t, store, WithStorageWriteStallTimeout(50*time.Millisecond))
	adapter := &heldBodyAdapter{body: bytes.Repeat([]byte("x"), 12<<20)}

	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
		if !errors.Is(r.err, ErrStorageWrite) || !errors.Is(r.err, storage.ErrWriteStalled) {
			t.Fatalf("err = %v, want a stalled storage write", r.err)
		}
	})
	if store.aborted.Load() != 1 || store.Len() != 0 {
		t.Fatalf("aborted=%d objects=%d", store.aborted.Load(), store.Len())
	}
	spoolLeft(t, gw, dir)
}

// A file whose checks read its bytes is answered ErrSpoolFull while the spool
// budget is taken: a failure for another attempt to retry, never a refusal
// passed to the other replicas.
func TestFill_AFullSpoolRefusesAFileItsChecksRead(t *testing.T) {
	store := newCommitStore()
	leaser := newMemLeaser()
	gw, group, dir := fillGateway(t, store, WithSpoolBudget(4))
	gw.Leaser, gw.leasePoll = leaser, 5*time.Millisecond
	adapter := &checkingAdapter{heldBodyAdapter: &heldBodyAdapter{body: []byte("a package file")}}

	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
		if !errors.Is(r.err, ErrSpoolFull) {
			t.Fatalf("err = %v, want ErrSpoolFull", r.err)
		}
		if got := outcomeOf(r.err).Status; got != OutcomeFailed {
			t.Fatalf("outcome = %q, want %q", got, OutcomeFailed)
		}
	})
	leaser.mu.Lock()
	if len(leaser.outcomes) != 1 {
		t.Errorf("lease outcomes = %v, want one", leaser.outcomes)
	}
	for holder, o := range leaser.outcomes {
		if o.Status != OutcomeFailed {
			t.Errorf("%s released with %q, want %q", holder, o.Status, OutcomeFailed)
		}
	}
	leaser.mu.Unlock()
	if store.Len() != 0 || store.aborted.Load() != 1 || adapter.described.Load() != 0 {
		t.Fatalf("objects=%d aborted=%d described=%d, want nothing stored or judged", store.Len(), store.aborted.Load(), adapter.described.Load())
	}
	spoolLeft(t, gw, dir)
}

// A file held only to its digest carries on when the spool budget runs out
// partway: the rest goes to storage from memory, the commit still waits for
// the digest, and the request reads the committed object back from storage.
func TestFill_AFullSpoolSendsADigestOnlyFileToStorageFromMemory(t *testing.T) {
	store := newCountingStore(0)
	gw, group, dir := fillGateway(t, store, WithSpoolBudget(1<<20))
	body := bytes.Repeat([]byte("0123456789abcdef"), (12<<20)/16)
	adapter := &heldBodyAdapter{body: body}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)

	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{}))
		if r.err != nil || !bytes.Equal(r.body, body) {
			t.Fatalf("got %d bytes, err %v; want the whole file", len(r.body), r.err)
		}
		if _, fromSpool := r.d.Body.(*spoolReader); fromSpool {
			t.Fatal("a file the spool could not hold was served from the spool")
		}
	})
	if got := store.ops.get.Load(); got != 2 {
		t.Fatalf("storage reads = %d, want the miss and the read back", got)
	}
	if store.ops.uploadPart.Load() != 3 || store.ops.complete.Load() != 1 {
		t.Fatalf("parts=%d completes=%d, want a 3-part upload", store.ops.uploadPart.Load(), store.ops.complete.Load())
	}
	if n := gw.directSlots.inUse(); n != 0 {
		t.Fatalf("%d storage-direct slot(s) still held", n)
	}
	spoolLeft(t, gw, dir)

	// With no storage-direct slot free, the fill is refused instead.
	gw.directSlots = newTenantSlots(0)
	other := art
	other.Name, other.Path = "other", "other-1.0.0.tgz"
	if r := receive(t, "the request", deliverAsync(context.Background(), gw, other, adapter, DeliverOptions{})); !errors.Is(r.err, ErrSpoolFull) {
		t.Fatalf("with no slot free: err = %v, want ErrSpoolFull", r.err)
	}
	spoolLeft(t, gw, dir)
}

// describedFacts records the facts the second blocklist check is asked about.
type describedFacts struct {
	mu    sync.Mutex
	facts []registry.Artifact
}

func (b *describedFacts) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.facts = append(b.facts, art)
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A described file larger than one spool holds is stored without being read
// for its facts, which the second blocklist check is told are unreadable.
func TestFill_AFileOverThePerFileCapIsStoredWithItsFactsUnread(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store, WithSpoolMaxFileBytes(8))
	checks := &describedFacts{}
	gw.Blocklist = checks
	adapter := &checkingAdapter{heldBodyAdapter: &heldBodyAdapter{body: []byte("a package file over the cap")}}

	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}))
		if r.err != nil || !bytes.Equal(r.body, adapter.body) {
			t.Fatalf("body=%q err=%v", r.body, r.err)
		}
	})
	if adapter.described.Load() != 0 {
		t.Fatal("the facts were read from a file the spool did not hold whole")
	}
	checks.mu.Lock()
	unread := false
	for _, f := range checks.facts {
		unread = unread || f.FactsUnreadable
	}
	checks.mu.Unlock()
	if !unread {
		t.Fatal("the second blocklist check was not told the facts are unreadable")
	}
	spoolLeft(t, gw, dir)
}

// A request that leaves while the file is being checked returns at once; the
// others are served when the checks pass.
func TestFill_ASubscriberThatLeavesDuringTheChecks(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	adapter := &checkingAdapter{heldBodyAdapter: &heldBodyAdapter{body: []byte("a package file")}, checking: make(chan struct{}), checked: make(chan struct{})}
	key := storageKey(robustnessPrincipal, fillArtifact)

	noGoroutineLeak(t, group, func() {
		leaving, leave := context.WithCancel(context.Background())
		left := deliverAsync(leaving, gw, fillArtifact, adapter, DeliverOptions{})
		joined(t, gw, key, 1)
		stay := []<-chan delivered{
			deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}),
			deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{}),
		}
		joined(t, gw, key, 3)
		<-adapter.checking
		leave()
		if r := receive(t, "the request that left", left); !errors.Is(r.err, context.Canceled) {
			t.Fatalf("the request that left: err = %v, want its own cancellation", r.err)
		}
		close(adapter.checked)
		for _, ch := range stay {
			if r := receive(t, "a request that stayed", ch); r.err != nil || !bytes.Equal(r.body, adapter.body) {
				t.Fatalf("body=%q err=%v", r.body, r.err)
			}
		}
	})
	if store.committed.Load() != 1 {
		t.Fatalf("commits = %d, want 1", store.committed.Load())
	}
	spoolLeft(t, gw, dir)
}

// A request that missed just before a fill committed finds the committed fill
// and reads the stored object, without a second upstream call. Once the object
// is gone again, a new fill fetches it.
func TestFill_ALateJoinerReadsTheCommittedFile(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes")}
	key := storageKey(robustnessPrincipal, fillArtifact)
	late := func() delivered {
		d, err := gw.deliverFill(context.Background(), robustnessPrincipal, store, key, fillArtifact, adapter, DeliverOptions{})
		if err != nil {
			return delivered{err: err}
		}
		defer func() { _ = d.Body.Close() }()
		b, err := io.ReadAll(d.Body)
		return delivered{d: d, body: b, err: err}
	}

	noGoroutineLeak(t, group, func() {
		if r := receive(t, "the first request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})); r.err != nil {
			t.Fatal(r.err)
		}
		writes := store.begun.Load()
		if r := late(); r.err != nil || string(r.body) != "tarball-bytes" {
			t.Fatalf("late joiner: body=%q err=%v", r.body, r.err)
		}
		if n := adapter.calls.Load(); n != 1 || store.begun.Load() != writes {
			t.Fatalf("upstream calls = %d, writes = %d; want the late joiner served from storage", n, store.begun.Load())
		}

		if err := store.Delete(context.Background(), key); err != nil {
			t.Fatal(err)
		}
		if r := late(); r.err != nil || string(r.body) != "tarball-bytes" {
			t.Fatalf("after the object went: body=%q err=%v", r.body, r.err)
		}
		if n := adapter.calls.Load(); n != 2 {
			t.Fatalf("upstream calls = %d, want a new fill once the object was gone", n)
		}
	})
	spoolLeft(t, gw, dir)
}

// The committed file is served from the spool, with the committed size and
// ETag. Its name is gone once the fill ends, but what holds its bytes (the
// small memory buffer, for a file this size) is counted against the budget
// until the last reader closes.
func TestFill_TheSpoolIsHeldUntilTheLastReaderCloses(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	key := storageKey(robustnessPrincipal, fillArtifact)
	size := int64(len(adapter.body))

	noGoroutineLeak(t, group, func() {
		type opened struct {
			d   Delivery
			err error
		}
		results := make(chan opened, 3)
		for range 3 {
			go func() {
				d, err := gw.Deliver(context.Background(), robustnessPrincipal, fillArtifact, adapter, DeliverOptions{})
				results <- opened{d, err}
			}()
		}
		joined(t, gw, key, 3)
		close(adapter.release)
		var bodies []io.ReadCloser
		for range 3 {
			r := <-results
			if r.err != nil {
				t.Fatal(r.err)
			}
			if _, ok := r.d.Body.(*spoolReader); !ok || r.d.Info.Size != size || r.d.Info.ETag == "" {
				t.Fatalf("delivery = %T, info %+v; want the spool with the committed size and ETag", r.d.Body, r.d.Info)
			}
			bodies = append(bodies, r.d.Body)
		}
		waitIdle(t, group)
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Fatal("the spool file is still named after its fill ended")
		}
		for i, rc := range bodies {
			if got := gw.serveBudget.inUse(); got != spoolSmallBytes || gw.spoolServing.Load() != spoolSmallBytes || gw.spoolBudget.inUse() != 0 {
				t.Fatalf("with %d reader(s) open: serving budget in use %d, serving %d, filling %d; want %d serving", len(bodies)-i, got, gw.spoolServing.Load(), gw.spoolBudget.inUse(), spoolSmallBytes)
			}
			if b, err := io.ReadAll(rc); err != nil || !bytes.Equal(b, adapter.body) {
				t.Fatalf("reader %d: %q, %v", i, b, err)
			}
			_ = rc.Close()
		}
	})
	spoolLeft(t, gw, dir)
}

// A redirect after a fill presigns with the committed size, without asking
// storage for it: the only Stats are the one that found the miss and the
// fill's one look at the committed object's modification time.
func TestFill_ARedirectUsesTheCommittedSize(t *testing.T) {
	store := &statCountingPresignStore{PresignStore: storagetest.NewPresignStore()}
	gw, group, _ := fillGateway(t, store)
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes")}
	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{Redirect: true}))
		if r.err != nil || r.d.Redirect == nil || r.d.Redirect.Size != int64(len(adapter.body)) {
			t.Fatalf("delivery = %+v, err %v; want a redirect with the committed size", r.d, r.err)
		}
	})
	if n := store.stats.Load(); n != 2 {
		t.Fatalf("stats = %d, want the one that found the miss and the fill's one", n)
	}
}

type statCountingPresignStore struct {
	*storagetest.PresignStore
	stats atomic.Int32
}

func (s *statCountingPresignStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	s.stats.Add(1)
	return s.PresignStore.Stat(ctx, key)
}

// panicBodyAdapter's body panics after its first read.
type panicBodyAdapter struct{ calls atomic.Int32 }

func (a *panicBodyAdapter) Name() string { return "npm" }

func (a *panicBodyAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	return io.NopCloser(io.MultiReader(bytes.NewReader([]byte("tar")), panicReader{})), nil
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("body exploded") }

// A panic in a fill fails every request waiting on it, aborts the upload,
// leaves nothing on local disk, and frees the key.
func TestFill_APanicFailsEverySubscriberAndLeavesNothing(t *testing.T) {
	store := newCommitStore()
	gw, group, dir := fillGateway(t, store)
	adapter := &panicBodyAdapter{}
	noGoroutineLeak(t, group, func() {
		if r := receive(t, "the request", deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})); r.err == nil {
			t.Fatal("a request on a panicked fill got no error")
		}
	})
	if store.aborted.Load() != 1 || store.Len() != 0 {
		t.Fatalf("aborted=%d objects=%d", store.aborted.Load(), store.Len())
	}
	spoolLeft(t, gw, dir)
	ok := &heldBodyAdapter{body: []byte("tarball-bytes")}
	if r := receive(t, "the next request", deliverAsync(context.Background(), gw, fillArtifact, ok, DeliverOptions{})); r.err != nil || string(r.body) != "tarball-bytes" {
		t.Fatalf("after the panic: body=%q err=%v", r.body, r.err)
	}
}

// Ending the fill stop context in the middle of a fill aborts its upload,
// releases the lease as a failure and gives back the spool.
func TestFill_TheFillStopContextAbortsTheUpload(t *testing.T) {
	store := newCommitStore()
	leaser := newMemLeaser()
	stop, stopFills := context.WithCancel(context.Background())
	gw, group, dir := fillGateway(t, store, WithFillStopContext(stop))
	gw.Leaser, gw.leasePoll = leaser, 5*time.Millisecond
	adapter := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	defer close(adapter.release)
	key := storageKey(robustnessPrincipal, fillArtifact)

	noGoroutineLeak(t, group, func() {
		ch := deliverAsync(context.Background(), gw, fillArtifact, adapter, DeliverOptions{})
		joined(t, gw, key, 1)
		waitUntil(t, "the upstream is read", func() bool { return gw.spoolBudget.inUse() > 0 })
		stopFills()
		if r := receive(t, "the request", ch); !errors.Is(r.err, ErrFillStopped) {
			t.Fatalf("err = %v, want ErrFillStopped", r.err)
		}
	})
	if store.aborted.Load() != 1 || store.Len() != 0 {
		t.Fatalf("aborted=%d objects=%d", store.aborted.Load(), store.Len())
	}
	if leaser.holds(key) {
		t.Fatal("the lease is still held")
	}
	leaser.mu.Lock()
	for holder, o := range leaser.outcomes {
		if o.Status != OutcomeFailed {
			t.Errorf("%s released with %q, want %q", holder, o.Status, OutcomeFailed)
		}
	}
	leaser.mu.Unlock()
	spoolLeft(t, gw, dir)
}

// One request per fill reports the upstream's health, whether the fill failed
// or stored the file.
func TestFill_OneRequestReportsTheUpstreamsHealth(t *testing.T) {
	store := newCommitStore()
	gw, group, _ := fillGateway(t, store)
	key := storageKey(robustnessPrincipal, fillArtifact)
	const subscribers = 5

	failing := &heldBodyAdapter{release: make(chan struct{}), fetchErr: &registry.ErrUpstreamStatus{StatusCode: http.StatusInternalServerError}}
	noGoroutineLeak(t, group, func() {
		results := make([]<-chan delivered, subscribers)
		for i := range results {
			results[i] = deliverAsync(context.Background(), gw, fillArtifact, failing, DeliverOptions{})
		}
		joined(t, gw, key, subscribers)
		close(failing.release)
		reporters := 0
		for _, ch := range results {
			r := receive(t, "a request", ch)
			var status *registry.ErrUpstreamStatus
			if !errors.As(r.err, &status) {
				t.Fatalf("err = %v, want the upstream's status", r.err)
			}
			if !HealthReported(r.err) {
				reporters++
			}
		}
		if reporters != 1 {
			t.Fatalf("%d requests report the failed fill's health, want 1", reporters)
		}
	})

	stored := &heldBodyAdapter{body: []byte("tarball-bytes"), release: make(chan struct{})}
	noGoroutineLeak(t, group, func() {
		results := make([]<-chan delivered, subscribers)
		for i := range results {
			results[i] = deliverAsync(context.Background(), gw, fillArtifact, stored, DeliverOptions{})
		}
		joined(t, gw, key, subscribers)
		close(stored.release)
		reporters := 0
		for _, ch := range results {
			r := receive(t, "a request", ch)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if !r.d.HealthReported {
				reporters++
			}
		}
		if reporters != 1 {
			t.Fatalf("%d requests report the stored fill's health, want 1", reporters)
		}
	})
}
