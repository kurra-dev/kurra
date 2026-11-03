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
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/transfer"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// streamTestEngine is an engine with the response-path middleware the real
// listeners install, in their order, so a cut connection reaches the client
// as one.
func streamTestEngine(deps Deps) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestLogger(), StreamTransfers(deps), AbortConnection(), gin.Recovery())
	return engine
}

// smallSendBuffer shrinks the send buffer of every connection the listener
// accepts, so a server write blocks as soon as a client stops reading.
type smallSendBuffer struct{ net.Listener }

func (l smallSendBuffer) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(4 << 10)
	}
	return conn, err
}

func startSmallBufferServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = smallSendBuffer{srv.Listener}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// dialSmallReadBuffer opens a connection with a small receive buffer and sends
// a GET for path on it.
func dialSmallReadBuffer(t *testing.T, srv *httptest.Server, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.(*net.TCPConn).SetReadBuffer(4 << 10)
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: kurra.test\r\n\r\n", path); err != nil {
		t.Fatal(err)
	}
	return conn
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type streamResult struct {
	sent int64
	err  error
	term transfer.Terminator
}

// A client that stops reading is cut once a write has waited the write idle
// timeout. The body is far larger than anything the two sockets can buffer
// (both buffers are shrunk to 4 KiB, and the client reads nothing), so the
// server's write must block; without a deadline it would block until the
// client closed the connection.
func TestStream_ClientThatStopsReadingIsCut(t *testing.T) {
	const idle = 300 * time.Millisecond
	results := make(chan streamResult, 1)
	engine := streamTestEngine(Deps{WriteIdleTimeout: idle})
	engine.GET("/s", func(c *gin.Context) {
		n, err := StreamBody(c, io.LimitReader(zeroReader{}, 1<<30), StreamOptions{})
		results <- streamResult{n, err, transferOf(c).outcome.Terminator}
	})
	srv := startSmallBufferServer(t, engine)

	start := time.Now()
	_ = dialSmallReadBuffer(t, srv, "/s")
	select {
	case r := <-results:
		if !errors.Is(r.err, os.ErrDeadlineExceeded) {
			t.Fatalf("stream ended with %v after %d bytes, want a write deadline error", r.err, r.sent)
		}
		if r.term != transfer.ClientTimeout {
			t.Fatalf("terminator = %s, want client_timeout", r.term)
		}
		if elapsed := time.Since(start); elapsed > idle+3*time.Second {
			t.Fatalf("cut after %v, want about %v", elapsed, idle)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the write to a client that stopped reading is still blocked")
	}
}

// A client that reads slowly but steadily is not cut, though the whole body
// takes several write idle timeouts to send. The idle timeout is well above
// the pause between reads, so a loaded CI runner's scheduling gaps do not
// cut the stream.
func TestStream_SlowReaderIsNotCut(t *testing.T) {
	const (
		idle  = time.Second
		size  = 512 << 10
		chunk = 16 << 10
		pause = 75 * time.Millisecond
	)
	results := make(chan streamResult, 1)
	engine := streamTestEngine(Deps{WriteIdleTimeout: idle})
	engine.GET("/s", func(c *gin.Context) {
		c.Header("Content-Length", strconv.Itoa(size))
		n, err := StreamBody(c, io.LimitReader(zeroReader{}, size), StreamOptions{})
		results <- streamResult{n, err, transferOf(c).outcome.Terminator}
	})
	srv := startSmallBufferServer(t, engine)

	conn := dialSmallReadBuffer(t, srv, "/s")
	resp, err := http.ReadResponse(bufio.NewReaderSize(conn, chunk), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	start := time.Now()
	var got int64
	buf := make([]byte, chunk)
	for {
		n, err := io.ReadFull(resp.Body, buf)
		got += int64(n)
		if err != nil {
			break
		}
		time.Sleep(pause)
	}
	if got != size {
		t.Fatalf("read %d of %d bytes", got, size)
	}
	if elapsed := time.Since(start); elapsed < 2*idle {
		t.Fatalf("the body took %v to read, under two idle timeouts: the test proves nothing", elapsed)
	}
	if r := <-results; r.err != nil || r.sent != size || r.term != transfer.None {
		t.Fatalf("stream ended with %v (%s) after %d bytes, want the whole body", r.err, r.term, r.sent)
	}
}

// cutStore serves its objects whole until cut is set, then fails every read
// cut bytes in with a storage error. The object's size still comes with the
// read, as it does from S3, so a response declares its length.
type cutStore struct {
	*memstore.Store
	cut atomic.Int64
}

func (s *cutStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.wrap(s.Store.Get(ctx, key))
}

func (s *cutStore) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	return s.wrap(s.Store.GetRange(ctx, key, offset))
}

func (s *cutStore) wrap(rc io.ReadCloser, err error) (io.ReadCloser, error) {
	cut := s.cut.Load()
	if err != nil || cut <= 0 {
		return rc, err
	}
	info, _ := storage.InfoOf(rc)
	return storage.InfoBody{ReadCloser: brokenBody{r: io.LimitReader(rc, cut), c: rc}, Info: info}, nil
}

// fetchThrough GETs url (on host, when set, with a bearer token) and reports
// the status, the body bytes read and whether the read ended cleanly.
func fetchThrough(t *testing.T, url, host, rangeSpec string) (status int, body []byte, readErr error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
		req.Header.Set("Authorization", "Bearer kurra_test")
	}
	if rangeSpec != "" {
		req.Header.Set("Range", rangeSpec)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, readErr = io.ReadAll(resp.Body)
	return resp.StatusCode, body, readErr
}

// requireCutTransfer fails unless the client saw a failed transfer: an error
// before the status, or a body that broke off.
func requireCutTransfer(t *testing.T, status int, body []byte, readErr error, full int) {
	t.Helper()
	if status == 0 {
		return
	}
	if readErr == nil {
		t.Fatalf("client read a clean %d-byte response (status %d) of a %d-byte file; want the transfer to fail", len(body), status, full)
	}
}

const cutAt = 40 << 10

// streamPathBody is an artifact large enough to break part way.
var streamPathBody = bytes.Repeat([]byte("0123456789abcdef"), 16<<10) // 256 KiB

// cargoStreamMirror serves the sparse index for foo 1.0.0 with crate's cksum
// and the crate itself; when breakAt is above zero, the download sends that
// many bytes of a response that declares them all and then drops the
// connection.
func cargoStreamMirror(t *testing.T, crate []byte, breakAt int) registries.Registry {
	t.Helper()
	sum := sha256.Sum256(crate)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"` + srv.URL + `/crates"}`))
		case "/3/f/foo":
			_, _ = fmt.Fprintf(w, `{"name":"foo","vers":"1.0.0","cksum":"%s","deps":[],"features":{},"yanked":false}`+"\n", hex.EncodeToString(sum[:]))
		case "/crates/foo/1.0.0/download":
			if breakAt <= 0 {
				_, _ = w.Write(crate)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(crate)))
			_, _ = w.Write(crate[:breakAt])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Cargo, Kind: registries.KindMirror, Slug: "crates",
		Addressing: registries.AddressingPath, UpstreamURL: srv.URL,
	}
}

func serveCargoThrough(t *testing.T, deps Deps, mirror registries.Registry) *httptest.Server {
	t.Helper()
	engine := streamTestEngine(deps)
	engine.GET("/cargo/*path", func(c *gin.Context) {
		withTestPrincipal(c)
		c.Set(registryContextKey, mirror)
		c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
		cargoHandler(deps)(c)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

// outcomeMeter returns a meter provider and a function that reports the body
// bytes it recorded, keyed "terminator/phase".
func outcomeMeter(t *testing.T) (metric.MeterProvider, func() map[string]int64) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	collect := func() map[string]int64 {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatal(err)
		}
		out := map[string]int64{}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name != "transfer.sent" {
					continue
				}
				for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
					out[attrString(dp.Attributes, "terminator", "phase")] += dp.Value
				}
			}
		}
		return out
	}
	return sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), collect
}

// requireOutcome fails unless the transfers recorded are exactly want.
func requireOutcome(t *testing.T, collect func() map[string]int64, want map[string]int64) {
	t.Helper()
	// The request log runs after the response; give the server a moment.
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := collect()
		if fmt.Sprint(got) == fmt.Sprint(want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfers recorded %v, want %v", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lastUsage is the most recent usage record, waiting briefly for the server to
// make it after the client saw the connection cut.
func lastUsage(t *testing.T, calls func() []int64, n int) int64 {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := calls()
		if len(got) >= n {
			if len(got) > n {
				t.Fatalf("usage recorded %d times (%v), want %d", len(got), got, n)
			}
			return got[n-1]
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage recorded %d times, want %d", len(got), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func usageBytes(s *usagetest.Store) func() []int64 {
	return func() []int64 {
		var out []int64
		for _, m := range s.Calls() {
			out = append(out, m.Bytes)
		}
		return out
	}
}

// A cached artifact whose storage read breaks part way is cut, and the bytes
// sent before the break are metered.
func TestStreamPath_WireHitStorageBreak(t *testing.T) {
	store := &cutStore{Store: memstore.New()}
	usage := &usagetest.Store{}
	mp, collect := outcomeMeter(t)
	deps := Deps{Gateway: cache.New(storagetest.Shared{Store: store}), Usage: usage, MeterProvider: mp}
	srv := serveCargoThrough(t, deps, cargoStreamMirror(t, streamPathBody, 0))

	if status, body, err := fetchThrough(t, srv.URL+"/cargo/x", "", ""); err != nil || status != http.StatusOK || !bytes.Equal(body, streamPathBody) {
		t.Fatalf("filling request: status %d, %d bytes, err %v", status, len(body), err)
	}
	store.cut.Store(cutAt)
	status, body, readErr := fetchThrough(t, srv.URL+"/cargo/x", "", "")
	requireCutTransfer(t, status, body, readErr, len(streamPathBody))
	if got := lastUsage(t, usageBytes(usage), 2); got != cutAt {
		t.Fatalf("usage metered %d bytes, want the %d sent", got, cutAt)
	}
	requireOutcome(t, collect, map[string]int64{"none/last": int64(len(streamPathBody)), "storage/data": cutAt})
}

// A miss whose upstream drops part way sends the client none of it, though
// the tenant's fetch_mode still says direct: the fill never commits, so the
// request is refused before its first byte.
func TestStreamPath_StoredDirectMissUpstreamBreakSendsNothing(t *testing.T) {
	deps := Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{settings.KeyFetchMode: "direct"}}
	srv := serveCargoThrough(t, deps, cargoStreamMirror(t, streamPathBody, cutAt))

	status, body, _ := fetchThrough(t, srv.URL+"/cargo/x", "", "")
	if status == http.StatusOK || len(body) >= cutAt {
		t.Fatalf("status %d with %d bytes, want a refusal carrying none of the file", status, len(body))
	}
}

// A cached OCI blob whose storage read breaks part way is cut, and the bytes
// sent before the break are metered.
func TestStreamPath_OCIBlobStorageBreak(t *testing.T) {
	deps, upstreams, usage := newOCITestDeps(t)
	store := &cutStore{Store: memstore.New()}
	deps.Gateway = cache.New(storagetest.Shared{Store: store})
	var collect func() map[string]int64
	deps.MeterProvider, collect = outcomeMeter(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker"})
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: ecosystem.Docker, UpstreamHost: "registry-1.docker.io"}
	digest := ociDigestOf(string(streamPathBody))
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/" + digest}
	if _, err := deps.Gateway.PutDirect(context.Background(), auth.Principal{TenantID: "t1"}, art, bytes.NewReader(streamPathBody)); err != nil {
		t.Fatal(err)
	}
	// The fake usage store is not safe for concurrent use: the mutex orders the
	// server's record before the test's read.
	var mu sync.Mutex
	router := ociTestHostRouter(deps, upstreams)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		router.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	store.cut.Store(cutAt)
	status, body, readErr := fetchThrough(t, srv.URL+"/v2/library/alpine/blobs/"+digest, "mirror.test", "")
	requireCutTransfer(t, status, body, readErr, len(streamPathBody))
	sizes := func() []int64 {
		mu.Lock()
		defer mu.Unlock()
		return append([]int64(nil), usage.sizes...)
	}
	if got := lastUsage(t, sizes, 1); got != cutAt {
		t.Fatalf("usage metered %d bytes, want the %d sent", got, cutAt)
	}
	requireOutcome(t, collect, map[string]int64{"storage/data": cutAt})
}

func serveHostedThrough(t *testing.T, store storage.Store, size int64, mp metric.MeterProvider, metered *atomic.Int64) *httptest.Server {
	t.Helper()
	gw := cache.New(storagetest.Shared{Store: store})
	file := HostedFile{
		Registry: registries.Registry{ID: "reg-1", TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted},
		Artifact: registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", StorageKey: "reg-1/objects/blob"},
		Name:     "left-pad", Version: "1.0.0", Size: size,
		ETag: `"abc"`, ModTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ContentType: "application/octet-stream", Class: registries.RouteArtifact,
	}
	engine := streamTestEngine(Deps{MeterProvider: mp})
	engine.GET("/f", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		ServeHostedFile(c, gw, file, HostedHooks{OwnBlocklistPolicy: true, Meter: func(n int64, _ bool) { metered.Store(n) }})
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

// A hosted file whose storage read breaks part way is cut, whole or ranged,
// and the bytes sent before the break are metered.
func TestStreamPath_HostedFileStorageBreak(t *testing.T) {
	for _, tc := range []struct{ name, rangeSpec string }{
		{"whole", ""},
		{"range", "bytes=1024-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &cutStore{Store: memstore.New()}
			if _, err := store.Store.Put(context.Background(), "reg-1/objects/blob", bytes.NewReader(streamPathBody)); err != nil {
				t.Fatal(err)
			}
			mp, collect := outcomeMeter(t)
			var metered atomic.Int64
			metered.Store(-1)
			srv := serveHostedThrough(t, store, int64(len(streamPathBody)), mp, &metered)
			store.cut.Store(cutAt)
			status, body, readErr := fetchThrough(t, srv.URL+"/f", "", tc.rangeSpec)
			requireCutTransfer(t, status, body, readErr, len(streamPathBody))
			if got := lastUsage(t, func() []int64 {
				if n := metered.Load(); n >= 0 {
					return []int64{n}
				}
				return nil
			}, 1); got != cutAt {
				t.Fatalf("metered %d bytes, want the %d sent", got, cutAt)
			}
			requireOutcome(t, collect, map[string]int64{"storage/data": cutAt})
		})
	}
}

// A hosted file storage cannot open is answered with an error, not cut, and
// recorded as a transfer that failed before its first byte.
func TestStreamPath_HostedFileOpenFailure(t *testing.T) {
	mp, collect := outcomeMeter(t)
	var metered atomic.Int64
	srv := serveHostedThrough(t, failingStore{Store: memstore.New()}, int64(len(streamPathBody)), mp, &metered)
	status, _, readErr := fetchThrough(t, srv.URL+"/f", "", "")
	if status != http.StatusBadGateway || readErr != nil {
		t.Fatalf("status %d, read error %v; want a clean 502", status, readErr)
	}
	requireOutcome(t, collect, map[string]int64{"storage/open": 0})
}

// A console download whose storage read breaks part way is cut, with or
// without a declared length, and the bytes sent before the break are metered.
func TestStreamPath_ConsoleStorageBreak(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func() storage.Store
	}{
		{"sized", func() storage.Store {
			s := &cutStore{Store: memstore.New()}
			s.cut.Store(cutAt)
			return s
		}},
		{"sizeless", func() storage.Store { return sizelessStore{Store: memstore.New(), cut: cutAt} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, query := consoleStreamFixture(t, tc.store(), string(streamPathBody))
			usage := &usagetest.Store{}
			deps.Usage = usage
			var collect func() map[string]int64
			deps.MeterProvider, collect = outcomeMeter(t)
			engine := streamTestEngine(deps)
			principal := systemRolePrincipal(t, tenancy.RolePublisher)
			engine.GET("/api/v1/tenants/:tenant_id/artifacts/download", func(c *gin.Context) {
				c.Set(principalContextKey, principal)
				downloadArtifactHandler(deps)(c)
			})
			srv := httptest.NewServer(engine)
			t.Cleanup(srv.Close)

			status, body, readErr := fetchThrough(t, srv.URL+"/api/v1/tenants/t1/artifacts/download?"+query, "", "")
			requireCutTransfer(t, status, body, readErr, len(streamPathBody))
			if got := lastUsage(t, usageBytes(usage), 1); got != cutAt {
				t.Fatalf("usage metered %d bytes, want the %d sent", got, cutAt)
			}
			requireOutcome(t, collect, map[string]int64{"storage/data": cutAt})
		})
	}
}
