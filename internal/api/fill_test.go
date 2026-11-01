package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// lastByteAdapter sends every byte of body but the last, signals held, and
// sends last only once release is closed.
type lastByteAdapter struct {
	body    []byte
	last    byte
	held    chan struct{}
	release chan struct{}
	once    sync.Once
}

func newLastByteAdapter(body []byte, last byte) *lastByteAdapter {
	return &lastByteAdapter{body: body, last: last, held: make(chan struct{}), release: make(chan struct{})}
}

func (a *lastByteAdapter) Name() string { return "npm" }

func (a *lastByteAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(&lastByteBody{ctx: ctx, a: a}), nil
}

type lastByteBody struct {
	ctx  context.Context
	a    *lastByteAdapter
	off  int
	done bool
}

func (b *lastByteBody) Read(p []byte) (int, error) {
	if head := len(b.a.body) - 1; b.off < head {
		n := copy(p, b.a.body[b.off:head])
		b.off += n
		return n, nil
	}
	if b.done {
		return 0, io.EOF
	}
	b.a.once.Do(func() { close(b.a.held) })
	select {
	case <-b.a.release:
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
	p[0] = b.a.last
	b.done = true
	return 1, nil
}

// fillRouter serves art through serveArtifactWithAdapter, the route every
// ecosystem's file download shares, from a cold store.
func fillRouter(t *testing.T, store storage.Store, art registry.Artifact, adapter registry.Adapter, opts ...cache.Option) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	deps, _, _ := newOCITestDeps(t)
	deps.Gateway = cache.New(storagetest.Shared{Store: store}, append([]cache.Option{cache.WithUpstreamRateLimit(0, 0), cache.WithSpoolDir(t.TempDir())}, opts...)...)
	r := gin.New()
	r.GET("/artifact", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact)
	})
	return r
}

// watchedRecorder is a ResponseRecorder that says, safely while the handler
// runs, whether anything has been written or flushed to it.
type watchedRecorder struct {
	*httptest.ResponseRecorder
	mu      sync.Mutex
	touched bool
	written int
}

func (w *watchedRecorder) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.touched = true
	w.ResponseRecorder.WriteHeader(code)
}

func (w *watchedRecorder) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.touched = true
	w.written += len(p)
	return w.ResponseRecorder.Write(p)
}

func (w *watchedRecorder) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.touched = true
	w.ResponseRecorder.Flush()
}

func (w *watchedRecorder) state() (bool, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.touched, w.written
}

var fillBody = bytes.Repeat([]byte("artifact-bytes-"), 4096)

// fillCases are a last byte that completes the file its digest names, and
// one that does not.
func fillCases() []struct {
	name   string
	last   byte
	status int
} {
	return []struct {
		name   string
		last   byte
		status int
	}{
		{"the checks pass", fillBody[len(fillBody)-1], http.StatusOK},
		{"the digest does not match", '!', http.StatusBadGateway},
	}
}

func fillArtifact() registry.Artifact {
	sum := sha256.Sum256(fillBody)
	return registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz", ExpectedSHA256: hex.EncodeToString(sum[:])}
}

// Nothing of a cold artifact, not even the status line, is written before its
// last byte has arrived and its checks have passed; a digest mismatch on the
// last byte is answered with the refusal and no artifact bytes.
func TestServeArtifact_ColdMissWritesNothingBeforeTheChecks(t *testing.T) {
	for _, tc := range fillCases() {
		t.Run(tc.name, func(t *testing.T) {
			adapter := newLastByteAdapter(fillBody, tc.last)
			router := fillRouter(t, memstore.New(), fillArtifact(), adapter)
			rec := &watchedRecorder{ResponseRecorder: httptest.NewRecorder()}
			done := make(chan struct{})
			go func() {
				defer close(done)
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/artifact", nil))
			}()

			<-adapter.held
			time.Sleep(50 * time.Millisecond)
			if touched, n := rec.state(); touched || n != 0 {
				t.Fatalf("before the last byte: response touched=%v with %d bytes, want nothing", touched, n)
			}
			close(adapter.release)
			<-done

			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			body := rec.Body.Bytes()
			switch tc.status {
			case http.StatusOK:
				if !bytes.Equal(body, fillBody) || rec.Header().Get("Content-Length") != strconv.Itoa(len(fillBody)) {
					t.Fatalf("got %d bytes, Content-Length %q; want the whole file with its length", len(body), rec.Header().Get("Content-Length"))
				}
			default:
				if bytes.Contains(body, fillBody[:64]) {
					t.Fatal("a refused file's bytes reached the client")
				}
			}
		})
	}
}

// The same, on the wire: a real server sends no byte, so no early flush, before
// the checks pass.
func TestServeArtifact_ColdMissSendsNothingOnTheWireBeforeTheChecks(t *testing.T) {
	for _, tc := range fillCases() {
		t.Run(tc.name, func(t *testing.T) {
			adapter := newLastByteAdapter(fillBody, tc.last)
			srv := httptest.NewServer(fillRouter(t, memstore.New(), fillArtifact(), adapter))
			defer srv.Close()
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err := fmt.Fprintf(conn, "GET /artifact HTTP/1.1\r\nHost: kurra.test\r\n\r\n"); err != nil {
				t.Fatal(err)
			}

			<-adapter.held
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			var one [1]byte
			n, err := conn.Read(one[:])
			var netErr net.Error
			if n != 0 || !errors.As(err, &netErr) || !netErr.Timeout() {
				t.Fatalf("before the last byte: read %d byte(s), err %v; want nothing on the wire", n, err)
			}

			close(adapter.release)
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.status)
			}
			if tc.status == http.StatusOK && !bytes.Equal(body, fillBody) {
				t.Fatalf("got %d bytes, want the whole file", len(body))
			}
			if tc.status != http.StatusOK && bytes.Contains(body, fillBody[:64]) {
				t.Fatal("a refused file's bytes reached the client")
			}
		})
	}
}

// describedAdapter's checks read each file from disk.
type describedAdapter struct{ body []byte }

func (a describedAdapter) Name() string { return "npm" }

func (a describedAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(a.body)), nil
}

func (describedAdapter) DescribesContent(registry.Artifact) bool { return true }

func (describedAdapter) DescribeContent(context.Context, registry.Artifact, registry.ContentFile) (registry.PackageFacts, bool) {
	return registry.PackageFacts{}, true
}

// failingCommitStore stores nothing: every commit fails.
type failingCommitStore struct{ *memstore.Store }

func (s failingCommitStore) Begin(ctx context.Context, key string, size int64) (storage.PendingObject, error) {
	p, err := s.Store.Begin(ctx, key, size)
	return failingCommit{p}, err
}

type failingCommit struct{ storage.PendingObject }

func (failingCommit) Commit(context.Context, int) (storage.ObjectInfo, error) {
	return storage.ObjectInfo{}, errors.New("bucket full")
}

// A cold fetch that stored nothing for a reason of kurra's own (no room to
// check it, or storage refusing the write) is a 503 with Retry-After, so the
// client retries.
func TestServeArtifact_AFillThatStoredNothingIs503(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	cases := []struct {
		name    string
		router  http.Handler
		message string
	}{
		{"the spool is full", fillRouter(t, memstore.New(), art, describedAdapter{body: fillBody}, cache.WithSpoolBudget(16)), spoolFullMessage},
		{"the commit fails", fillRouter(t, failingCommitStore{memstore.New()}, art, describedAdapter{body: fillBody}), storageWriteMessage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/artifact", nil))
			secs, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
			if rec.Code != http.StatusServiceUnavailable || secs < 5 || secs > 8 {
				t.Fatalf("status %d, Retry-After %q; want 503 with Retry-After of 5s to 8s", rec.Code, rec.Header().Get("Retry-After"))
			}
			if !bytes.Contains(rec.Body.Bytes(), []byte(tc.message)) || bytes.Contains(rec.Body.Bytes(), fillBody[:64]) {
				t.Fatalf("body %q, want %q and no artifact bytes", rec.Body.String(), tc.message)
			}
		})
	}
}
