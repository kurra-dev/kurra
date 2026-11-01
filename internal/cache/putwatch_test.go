package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	s3store "github.com/kurra-dev/kurra/internal/storage/s3"
)

// stallingPutStore takes the first readFirst bytes of a write and then stops
// answering until the write is abandoned; while healthy is set it writes
// normally. It cannot commit, so a cold fill stages and promotes.
type stallingPutStore struct {
	storage.Store
	readFirst int64
	healthy   atomic.Bool
}

func (s *stallingPutStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if s.healthy.Load() {
		return s.Store.Put(ctx, key, r)
	}
	n, err := io.Copy(io.Discard, io.LimitReader(r, s.readFirst))
	if err != nil {
		return n, err
	}
	<-ctx.Done()
	return n, ctx.Err()
}

// A write storage stops answering is abandoned: the fill fails as storage's,
// every request coalesced on it gets the failure, and the lease is released
// as a failure another attempt may retry, after which the file is fetched.
func TestPopulate_AStalledWriteIsAbandoned(t *testing.T) {
	store := &stallingPutStore{Store: memstore.New(), readFirst: 1 << 20}
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	leaser := newMemLeaser()
	gw := replica(t, store, adapter, leaser)
	WithStorageWriteStallTimeout(100 * time.Millisecond)(gw)

	results := []<-chan fetchResult{fetchAsync(gw, adapter, context.Background()), fetchAsync(gw, adapter, context.Background())}
	for i, ch := range results {
		select {
		case r := <-ch:
			if !errors.Is(r.err, storage.ErrWriteStalled) || !errors.Is(r.err, ErrStorage) {
				t.Fatalf("request %d: got %v, want a stalled storage write", i, r.err)
			}
			var term interface{ TransferTerminator() string }
			if !errors.As(r.err, &term) || term.TransferTerminator() != "storage_timeout" {
				t.Fatalf("request %d: a stalled write must name storage as the terminator", i)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("request %d is still waiting on a stalled write", i)
		}
	}
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	if leaser.holds(key) {
		t.Fatal("the lease is still held after the write was abandoned")
	}
	leaser.mu.Lock()
	if len(leaser.outcomes) == 0 {
		t.Error("the lease was released with no outcome")
	}
	for holder, o := range leaser.outcomes {
		if o.Status != OutcomeFailed {
			t.Errorf("%s released with %q, want %q", holder, o.Status, OutcomeFailed)
		}
	}
	leaser.mu.Unlock()

	store.healthy.Store(true)
	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if r.err != nil || string(r.body) != "tarball" {
			t.Fatalf("after storage recovered: %q, %v", r.body, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the key is still held by the abandoned write")
	}
}

// An S3 bucket that takes an upload and never answers it is given up on at
// the stall timeout, not its response header timeout.
func TestPopulate_AStalledS3UploadIsAbandoned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		case http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	store, err := s3store.New(context.Background(), s3store.Config{
		Bucket: "b", Region: "us-east-1", Endpoint: srv.URL, ForcePathStyle: true, AccessKeyID: "x", SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	gw := robustnessGateway(t, store, adapter)
	WithStorageWriteStallTimeout(200 * time.Millisecond)(gw)
	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if !errors.Is(r.err, storage.ErrWriteStalled) {
			t.Fatalf("got %v, want storage.ErrWriteStalled", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the fill is still waiting on an upload storage never answered")
	}
}

// slowPutStore takes a write a byte at a time, pausing between bytes for less
// than the stall timeout. It cannot commit, so a cold fill stages and
// promotes.
type slowPutStore struct {
	storage.Store
	pause time.Duration
}

func (s slowPutStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	var buf bytes.Buffer
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		buf.Write(b[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		time.Sleep(s.pause)
	}
	return s.Store.Put(ctx, key, &buf)
}

// A write that keeps taking bytes, however slowly, completes.
func TestPopulate_ASlowButProgressingWriteCompletes(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	gw := robustnessGateway(t, slowPutStore{memstore.New(), 30 * time.Millisecond}, adapter)
	WithStorageWriteStallTimeout(100 * time.Millisecond)(gw)
	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if r.err != nil || string(r.body) != "tarball-bytes" {
			t.Fatalf("got %q, %v", r.body, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a slow write never finished")
	}
}

// pacedAdapter sends its body a byte at a time, pausing between bytes.
type pacedAdapter struct {
	fakeAdapter
	pause time.Duration
}

func (a *pacedAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	go func() {
		for _, c := range []byte(a.body) {
			time.Sleep(a.pause)
			if _, err := pw.Write([]byte{c}); err != nil {
				return
			}
		}
		_ = pw.Close()
	}()
	return pr, nil
}

// Time the write spends waiting on a slow upstream is not storage's: only
// time away from its source counts toward the stall.
func TestPopulate_ASlowUpstreamDoesNotTripTheWriteWatchdog(t *testing.T) {
	adapter := &pacedAdapter{fakeAdapter{name: "npm", body: "tarball"}, 60 * time.Millisecond}
	gw := robustnessGateway(t, memstore.New(), adapter)
	WithStorageWriteStallTimeout(30 * time.Millisecond)(gw)
	WithUpstreamMinRate(-1, 0)(gw)
	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if r.err != nil || string(r.body) != "tarball" {
			t.Fatalf("got %q, %v", r.body, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the fetch never finished")
	}
}

// In direct mode a stalled write fails the client's stream at the stall
// timeout instead of holding it for ever.
func TestFetchDirect_AStalledWriteFailsTheStream(t *testing.T) {
	store := &stallingPutStore{Store: memstore.New(), readFirst: 1}
	adapter := &fakeAdapter{name: "npm", body: string(bytes.Repeat([]byte("x"), 64<<10))}
	gw := robustnessGateway(t, store, adapter)
	WithStorageWriteStallTimeout(100 * time.Millisecond)(gw)

	done := make(chan error, 1)
	go func() {
		rc, _, err := gw.fetchMode(context.Background(), robustnessPrincipal, robustnessArtifact, adapter, FetchModeDirect)
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = rc.Close() }()
		_, err = io.ReadAll(rc)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, storage.ErrWriteStalled) {
			t.Fatalf("got %v, want storage.ErrWriteStalled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the client's stream is still held by a stalled write")
	}
}
