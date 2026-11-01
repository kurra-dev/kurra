package cache

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// latencyStore adds a fixed round-trip time to every storage request, as a
// remote object store does.
type latencyStore struct {
	*memstore.Store
	rtt time.Duration
}

func (s latencyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	time.Sleep(s.rtt)
	return s.Store.Get(ctx, key)
}

func (s latencyStore) Exists(ctx context.Context, key string) (bool, error) {
	time.Sleep(s.rtt)
	return s.Store.Exists(ctx, key)
}

func (s latencyStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	time.Sleep(s.rtt)
	return s.Store.Stat(ctx, key)
}

// countingStore is latencyStore with the same round trip on every other
// request too, and a count of each request by operation, so a benchmark can
// report what one operation of its own cost in storage requests.
type countingStore struct {
	latencyStore
	ops *storageOps
}

func newCountingStore(rtt time.Duration) countingStore {
	return countingStore{latencyStore: latencyStore{Store: memstore.New(), rtt: rtt}, ops: &storageOps{}}
}

// storageOps counts storage requests by operation.
type storageOps struct {
	get, getRange, exists, stat, put, copy, del, list loadtest.Counter
	// The requests of a multipart upload.
	create, uploadPart, complete, abort loadtest.Counter
}

func (o *storageOps) each(fn func(name string, c *loadtest.Counter)) {
	fn("get", &o.get)
	fn("get-range", &o.getRange)
	fn("exists", &o.exists)
	fn("stat", &o.stat)
	fn("put", &o.put)
	fn("copy", &o.copy)
	fn("delete", &o.del)
	fn("list", &o.list)
	fn("create-upload", &o.create)
	fn("upload-part", &o.uploadPart)
	fn("complete-upload", &o.complete)
	fn("abort-upload", &o.abort)
}

// total is every request counted so far.
func (o *storageOps) total() int64 {
	var n int64
	o.each(func(_ string, c *loadtest.Counter) { n += c.Load() })
	return n
}

// reset zeroes every count, typically before b.ResetTimer.
func (o *storageOps) reset() {
	o.each(func(_ string, c *loadtest.Counter) { c.Reset() })
}

// report reports storage-requests/op, and storage-<operation>/op for each
// operation that was used.
func (o *storageOps) report(b *testing.B) {
	b.Helper()
	b.ReportMetric(float64(o.total())/float64(b.N), "storage-requests/op")
	o.each(func(name string, c *loadtest.Counter) {
		if c.Load() > 0 {
			c.ReportPerOp(b, "storage-"+name+"/op")
		}
	})
}

func (s countingStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.ops.get.Add(1)
	return s.latencyStore.Get(ctx, key)
}

func (s countingStore) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	s.ops.getRange.Add(1)
	time.Sleep(s.rtt)
	return s.Store.GetRange(ctx, key, offset)
}

func (s countingStore) Exists(ctx context.Context, key string) (bool, error) {
	s.ops.exists.Add(1)
	return s.latencyStore.Exists(ctx, key)
}

func (s countingStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	s.ops.stat.Add(1)
	return s.latencyStore.Stat(ctx, key)
}

func (s countingStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	s.ops.put.Add(1)
	time.Sleep(s.rtt)
	return s.Store.Put(ctx, key, r)
}

func (s countingStore) Copy(ctx context.Context, src, dst string) error {
	s.ops.copy.Add(1)
	time.Sleep(s.rtt)
	return s.Store.Copy(ctx, src, dst)
}

func (s countingStore) Delete(ctx context.Context, key string) error {
	s.ops.del.Add(1)
	time.Sleep(s.rtt)
	return s.Store.Delete(ctx, key)
}

func (s countingStore) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (storage.PrefixPage, error) {
	s.ops.list.Add(1)
	time.Sleep(s.rtt)
	return s.Store.ListPrefix(ctx, prefix, cursor, limit)
}

func (s countingStore) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	s.ops.del.Add(1)
	time.Sleep(s.rtt)
	return s.Store.DeletePrefix(ctx, prefix)
}

// Begin counts a Committer's writes as S3 sends them: part 1 is held back
// until a second part arrives, so an object of one part is a single PUT at
// Commit and a larger one a multipart upload.
func (s countingStore) Begin(ctx context.Context, key string, size int64) (storage.PendingObject, error) {
	p, err := s.Store.Begin(ctx, key, size)
	if err != nil {
		return nil, err
	}
	return &countingPending{PendingObject: p, s: s}, nil
}

type countingPending struct {
	storage.PendingObject
	s countingStore

	mu        sync.Mutex
	multipart bool
	held      bool // part 1 is waiting for a second part or Commit
}

func (p *countingPending) request(c *loadtest.Counter) {
	c.Add(1)
	time.Sleep(p.s.rtt)
}

func (p *countingPending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	p.mu.Lock()
	if n == 1 && !p.multipart {
		p.held = true
		p.mu.Unlock()
		return p.PendingObject.Part(ctx, n, r, size)
	}
	create, held := !p.multipart, p.held
	p.multipart, p.held = true, false
	p.mu.Unlock()
	if create {
		p.request(&p.s.ops.create)
	}
	if held {
		p.request(&p.s.ops.uploadPart)
	}
	p.request(&p.s.ops.uploadPart)
	return p.PendingObject.Part(ctx, n, r, size)
}

func (p *countingPending) Commit(ctx context.Context, parts int) (storage.ObjectInfo, error) {
	p.mu.Lock()
	multipart := p.multipart
	p.mu.Unlock()
	if multipart {
		p.request(&p.s.ops.complete)
	} else {
		p.request(&p.s.ops.put)
	}
	return p.PendingObject.Commit(ctx, parts)
}

func (p *countingPending) Abort(ctx context.Context) error {
	p.mu.Lock()
	multipart := p.multipart
	p.mu.Unlock()
	if multipart {
		p.request(&p.s.ops.abort)
	}
	return p.PendingObject.Abort(ctx)
}

func benchHit(b *testing.B, opts DeliverOptions) {
	b.Helper()
	store := latencyStore{Store: memstore.New(), rtt: 2 * time.Millisecond}
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	gw := robustnessGateway(b, store, adapter)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		d, err := gw.Deliver(context.Background(), robustnessPrincipal, robustnessArtifact, adapter, opts)
		if err != nil {
			b.Fatal(err)
		}
		_ = d.Body.Close()
	}
}

// A streamed hit: one storage request, the read.
func BenchmarkHit_StreamedWithOneStorageRequest(b *testing.B) {
	benchHit(b, DeliverOptions{})
}

// The same hit when the delivery path must ask for the size first, as a
// redirect does (this store cannot presign, so it then streams): two requests.
func BenchmarkHit_StatThenGet(b *testing.B) {
	benchHit(b, DeliverOptions{Redirect: true})
}
