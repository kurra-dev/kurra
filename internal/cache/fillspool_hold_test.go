package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// The spool charges the budget for the capacity of what holds the bytes: a
// small buffer for a small file, a larger one as it grows, then the file and
// its write buffer, with the memory given back once the file holds its bytes.
func TestFillSpool_ChargesWhatHoldsTheBytes(t *testing.T) {
	budget := newSpoolBudget(1 << 30)
	s := newFillSpool(t.TempDir(), budget, 1<<30, -1, new(atomic.Int64))
	write := func(n int) {
		t.Helper()
		if err := s.write(bytes.Repeat([]byte("x"), n)); err != nil {
			t.Fatal(err)
		}
	}
	write(16 << 10)
	if got := budget.inUse(); got != spoolSmallBytes {
		t.Fatalf("a 16 KiB file holds %d, want the small buffer of %d", got, spoolSmallBytes)
	}
	write(64 << 10)
	if got := budget.inUse(); got != spoolBufferBytes {
		t.Fatalf("an 80 KiB file holds %d, want the buffer of %d", got, spoolBufferBytes)
	}
	write(spoolBufferBytes)
	if s.f == nil || s.mem != nil {
		t.Fatal("a file past the buffer is not on disk, or kept its memory")
	}
	if got, want := budget.inUse(), s.n+spoolBufferBytes; got != want {
		t.Fatalf("on disk: holds %d, want the bytes and the write buffer, %d", got, want)
	}
	s.doneWriting()
	if got := budget.inUse(); got != s.n {
		t.Fatalf("done writing: holds %d, want the bytes, %d", got, s.n)
	}
	s.unlink()
	s.release()
	if got := budget.inUse(); got != 0 {
		t.Fatalf("released: holds %d", got)
	}
}

// A file whose size is known takes the buffer that fits it, or goes to disk
// from its first byte.
func TestFillSpool_AKnownSizeChoosesWhereTheBytesGo(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int64
		want   int64
		onDisk bool
	}{
		{"small", 8 << 10, spoolSmallBytes, false},
		{"between", 100 << 10, spoolBufferBytes, false},
		{"large", 4 << 20, 1 + spoolBufferBytes, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := newSpoolBudget(1 << 30)
			s := newFillSpool(t.TempDir(), budget, 1<<30, tc.size, new(atomic.Int64))
			if err := s.write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			if got := budget.inUse(); got != tc.want || (s.f != nil) != tc.onDisk {
				t.Fatalf("holds %d on disk=%v, want %d on disk=%v", got, s.f != nil, tc.want, tc.onDisk)
			}
			s.doneWriting()
			s.unlink()
			s.release()
			if got := budget.inUse(); got != 0 {
				t.Fatalf("released: holds %d", got)
			}
		})
	}
}

// sizedAdapter answers with body, saying its size, and counts the bytes read.
type sizedAdapter struct {
	body []byte
	read atomic.Int64
}

func (a *sizedAdapter) Name() string { return "npm" }

func (a *sizedAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return sizedBodyOf{r: bytes.NewReader(a.body), a: a}, nil
}

type sizedBodyOf struct {
	r *bytes.Reader
	a *sizedAdapter
}

func (b sizedBodyOf) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.a.read.Add(int64(n))
	return n, err
}

func (b sizedBodyOf) Close() error    { return nil }
func (b sizedBodyOf) BodySize() int64 { return b.r.Size() }

// A file the upstream says is larger than one spool holds goes to storage
// from its first byte, and is refused before a byte is read when no
// storage-direct slot is free.
func TestFill_AKnownLargeFileSkipsTheSpool(t *testing.T) {
	store := newCountingStore(0)
	gw, group, dir := fillGateway(t, store, WithSpoolMaxFileBytes(1<<20))
	adapter := &sizedAdapter{body: bytes.Repeat([]byte("k"), 2<<20)}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(adapter.body)

	noGoroutineLeak(t, group, func() {
		r := receive(t, "the request", deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{}))
		if r.err != nil || !bytes.Equal(r.body, adapter.body) {
			t.Fatalf("got %d bytes, err %v", len(r.body), r.err)
		}
		if _, fromSpool := r.d.Body.(*spoolReader); fromSpool {
			t.Fatal("served from the spool")
		}
	})
	spoolLeft(t, gw, dir)

	gw.directSlots = newTenantSlots(0)
	adapter.read.Store(0)
	other := art
	other.Name, other.Path = "other", "other-1.0.0.tgz"
	if r := receive(t, "the request", deliverAsync(context.Background(), gw, other, adapter, DeliverOptions{})); !errors.Is(r.err, ErrSpoolFull) {
		t.Fatalf("with no slot free: err = %v, want ErrSpoolFull", r.err)
	}
	if n := adapter.read.Load(); n != 0 {
		t.Fatalf("read %d bytes of a file that could not be held", n)
	}
	spoolLeft(t, gw, dir)
}

// pausingAdapter sends body, stopping after pauseAt bytes until release is
// closed.
type pausingAdapter struct {
	body    []byte
	pauseAt int
	paused  chan struct{}
	release chan struct{}
	once    sync.Once
}

func (a *pausingAdapter) Name() string { return "npm" }

func (a *pausingAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(&pausingBody{ctx: ctx, a: a}), nil
}

type pausingBody struct {
	ctx context.Context
	a   *pausingAdapter
	off int
}

func (b *pausingBody) Read(p []byte) (int, error) {
	if b.off == b.a.pauseAt {
		b.a.once.Do(func() { close(b.a.paused) })
		select {
		case <-b.a.release:
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
	}
	end := len(b.a.body)
	if b.off < b.a.pauseAt {
		end = b.a.pauseAt
	}
	if b.off == len(b.a.body) {
		return 0, io.EOF
	}
	n := copy(p, b.a.body[b.off:end])
	b.off += n
	return n, nil
}

// heldFirstStore holds part 1's reader until Commit and reads it only then,
// as S3 does for an upload that may yet be a single PUT.
type heldFirstStore struct{ *memstore.Store }

func (s heldFirstStore) Begin(ctx context.Context, key string, size int64) (storage.PendingObject, error) {
	p, err := s.Store.Begin(ctx, key, size)
	if err != nil {
		return nil, err
	}
	return &heldFirstPending{PendingObject: p}, nil
}

type heldFirstPending struct {
	storage.PendingObject
	mu    sync.Mutex
	first io.ReadSeeker
	size  int64
}

func (p *heldFirstPending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	if n == 1 {
		p.mu.Lock()
		p.first, p.size = r, size
		p.mu.Unlock()
		return nil
	}
	return p.PendingObject.Part(ctx, n, r, size)
}

func (p *heldFirstPending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	first, size := p.first, p.size
	p.mu.Unlock()
	if _, err := first.Seek(0, io.SeekStart); err != nil {
		return storage.ObjectInfo{}, err
	}
	if err := p.PendingObject.Part(ctx, 1, first, size); err != nil {
		return storage.ObjectInfo{}, err
	}
	return p.PendingObject.Commit(ctx, parts)
}

// A fill that goes to storage from memory after sending parts from the spool
// gives the spool back while it carries on, and the part 1 a store holds until
// the commit is sent again from memory, so the committed file is whole.
func TestFill_AStorageDirectFillGivesItsSpoolBack(t *testing.T) {
	const part = 5 << 20
	store := heldFirstStore{memstore.New()}
	gw, group, dir := fillGateway(t, store, WithSpoolBudget(part+part/2))
	body := make([]byte, 3*part+part/3)
	for i := range body {
		body[i] = byte(i * 7)
	}
	adapter := &pausingAdapter{body: body, pauseAt: 2*part + part/2, paused: make(chan struct{}), release: make(chan struct{})}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(body)

	noGoroutineLeak(t, group, func() {
		got := deliverAsync(context.Background(), gw, art, adapter, DeliverOptions{})
		receiveClosed(t, "the pause", adapter.paused)
		waitUntil(t, "the spool is given back while the fill runs", func() bool { return gw.spoolBudget.inUse() == 0 })
		close(adapter.release)
		r := receive(t, "the request", got)
		if r.err != nil || !bytes.Equal(r.body, body) {
			t.Fatalf("got %d bytes, err %v; want the whole file", len(r.body), r.err)
		}
	})
	spoolLeft(t, gw, dir)
}

func receiveClosed(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	waitUntil(t, what, func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}
