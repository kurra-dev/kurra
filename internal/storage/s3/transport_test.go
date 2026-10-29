package s3

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/kurra-dev/kurra/internal/registry"
)

// transportOf returns the transport behind one of an httpClient's doers.
func transportOf(t *testing.T, d doer) *http.Transport {
	t.Helper()
	switch c := d.(type) {
	case *awshttp.BuildableClient:
		return c.GetTransport()
	case *http.Client:
		tr, ok := c.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("client transport is a %T", c.Transport)
		}
		return tr
	}
	t.Fatalf("doer is a %T", d)
	return nil
}

// Every kind of storage client pools for concurrency and bounds a stalled
// endpoint; only the slow server-side operations wait for headers unbounded.
func TestStorageClients_PoolAndTimeoutsOnEveryKind(t *testing.T) {
	for _, tc := range []struct {
		name    string
		client  *httpClient
		guarded bool
	}{
		{"shared", sharedClient(), false},
		{"guarded", guardedClient(false), true},
		{"guarded private", guardedClient(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, d := range []struct {
				name          string
				doer          doer
				headerTimeout time.Duration
			}{{"std", tc.client.std, responseHeaderTimeout}, {"slow", tc.client.slow, 0}} {
				tr := transportOf(t, d.doer)
				if tr.MaxIdleConnsPerHost != maxIdleConnsPerHost || tr.MaxIdleConns != maxIdleConns {
					t.Errorf("%s: idle conns %d per host, %d total; want %d, %d", d.name, tr.MaxIdleConnsPerHost, tr.MaxIdleConns, maxIdleConnsPerHost, maxIdleConns)
				}
				if tr.IdleConnTimeout != idleConnTimeout || tr.TLSHandshakeTimeout != tlsHandshakeTimeout {
					t.Errorf("%s: idle timeout %v, TLS handshake timeout %v", d.name, tr.IdleConnTimeout, tr.TLSHandshakeTimeout)
				}
				if tr.ResponseHeaderTimeout != d.headerTimeout {
					t.Errorf("%s: ResponseHeaderTimeout %v, want %v", d.name, tr.ResponseHeaderTimeout, d.headerTimeout)
				}
				if tc.guarded && (tr.DialContext == nil || d.doer.(*http.Client).CheckRedirect == nil) {
					t.Errorf("%s: a guarded client must re-check every dial and redirect", d.name)
				}
				if bc, ok := d.doer.(*awshttp.BuildableClient); ok && bc.GetDialer().Timeout != dialTimeout {
					t.Errorf("%s: dial timeout %v, want %v", d.name, bc.GetDialer().Timeout, dialTimeout)
				}
				if bc, ok := d.doer.(*awshttp.BuildableClient); ok && (bc.GetDialer().Control != nil) != (registry.DialControl != nil) {
					t.Errorf("%s: the dialer does not set the TCP user timeout", d.name)
				}
			}
			if tc.client.shared == tc.guarded {
				t.Errorf("shared = %v: only the unguarded pool is shared", tc.client.shared)
			}
		})
	}
}

// A restricted endpoint gets a pool of its own; an unrestricted or AWS one
// the shared pool.
func TestStores_PickTheirPool(t *testing.T) {
	ctx := context.Background()
	restricted, err := New(ctx, Config{Bucket: "b", Region: "us-east-1", Endpoint: "https://storage.example.com", AccessKeyID: "x", SecretAccessKey: "y", RestrictEndpointToSafeHosts: true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := New(ctx, Config{Bucket: "b", Region: "us-east-1", Endpoint: "https://storage.example.com", AccessKeyID: "x", SecretAccessKey: "y", RestrictEndpointToSafeHosts: true, AllowPrivateEndpoint: true})
	if err != nil {
		t.Fatal(err)
	}
	if restricted.http.shared || other.http.shared || restricted.http == other.http {
		t.Fatal("each restricted store must have a pool of its own")
	}
	open, err := New(ctx, Config{Bucket: "b", Region: "us-east-1", Endpoint: "http://rustfs:9000", AccessKeyID: "x", SecretAccessKey: "y"})
	if err != nil {
		t.Fatal(err)
	}
	assumed := NewAssumeRole(AssumeRoleConfig{Bucket: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r", STSClient: nil})
	if open.http != sharedClient() || assumed.http != sharedClient() {
		t.Fatal("unrestricted stores must share the one pool")
	}
}

type recordingDoer struct {
	name string
	next doer
	mu   *sync.Mutex
	log  *[]string
}

func (r recordingDoer) Do(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	*r.log = append(*r.log, r.name+" "+awsmiddleware.GetOperationName(req.Context()))
	r.mu.Unlock()
	return r.next.Do(req)
}

// fakeS3 answers the handful of calls these tests make; delay holds back the
// headers of the operations it names.
func fakeS3(t *testing.T, delay map[string]time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		op := "GetObject"
		switch {
		case r.Method == http.MethodHead:
			op = "HeadObject"
		case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
			op = "CopyObject"
		case r.Method == http.MethodPost && r.URL.Query().Has("uploadId"):
			op = "CompleteMultipartUpload"
		}
		select {
		case <-time.After(delay[op]):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("ETag", `"e"`)
		switch op {
		case "HeadObject":
			w.Header().Set("Content-Length", "3")
		case "CopyObject":
			_, _ = io.WriteString(w, `<CopyObjectResult><ETag>"e"</ETag></CopyObjectResult>`)
		case "CompleteMultipartUpload":
			_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><ETag>"e"</ETag></CompleteMultipartUploadResult>`)
		default:
			_, _ = io.WriteString(w, "abc")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testStore(srv *httptest.Server, hc *httpClient) *Store {
	return newStore(storeParams{
		bucket: "b", region: "us-east-1", endpoint: srv.URL, forcePathStyle: true,
		creds: credentials.NewStaticCredentialsProvider("x", "y", ""), client: hc,
	})
}

func completeUpload(ctx context.Context, s *Store) error {
	_, err := s.client.CompleteMultipartUpload(ctx, &awss3.CompleteMultipartUploadInput{
		Bucket: aws.String(s.bucket), Key: aws.String("k"), UploadId: aws.String("u"),
	})
	return err
}

// A copy and a multipart completion go through the client without a header
// timeout; everything else through the one with it.
func TestHTTPClient_RoutesSlowServerSideOperations(t *testing.T) {
	srv := fakeS3(t, nil)
	var mu sync.Mutex
	var log []string
	s := testStore(srv, &httpClient{
		std:  recordingDoer{"std", http.DefaultClient, &mu, &log},
		slow: recordingDoer{"slow", http.DefaultClient, &mu, &log},
	})
	ctx := context.Background()
	rc, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if err := s.Copy(ctx, "k", "k2"); err != nil {
		t.Fatal(err)
	}
	if err := completeUpload(ctx, s); err != nil {
		t.Fatal(err)
	}
	want := []string{"std GetObject", "std HeadObject", "slow CopyObject", "slow CompleteMultipartUpload"}
	if !slices.Equal(log, want) {
		t.Fatalf("calls %q, want %q", log, want)
	}
}

func plainClient(headerTimeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tune(headerTimeout)(tr)
	return &http.Client{Transport: tr}
}

// Storage that accepts a read and never answers is given up on; a slow copy
// is waited for.
func TestStore_ResponseHeaderTimeout(t *testing.T) {
	srv := fakeS3(t, map[string]time.Duration{"GetObject": 2 * time.Second, "CopyObject": 300 * time.Millisecond, "CompleteMultipartUpload": 300 * time.Millisecond})
	s := testStore(srv, &httpClient{std: plainClient(100 * time.Millisecond), slow: plainClient(0)})
	ctx := context.Background()
	_, err := s.client.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String("k")},
		func(o *awss3.Options) { o.RetryMaxAttempts = 1 })
	if err == nil || !strings.Contains(err.Error(), "timeout awaiting response headers") {
		t.Fatalf("Get: want a header timeout, got %v", err)
	}
	if err := s.Copy(ctx, "k", "k2"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if err := completeUpload(ctx, s); err != nil {
		t.Fatalf("CompleteMultipartUpload: %v", err)
	}
}

// connWatcher counts a server's new and closed connections.
type connWatcher struct{ opened, closed atomic.Int64 }

func (w *connWatcher) watch(srv *httptest.Server) {
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			w.opened.Add(1)
		case http.StateClosed, http.StateHijacked:
			w.closed.Add(1)
		}
	}
}

func watchedS3(t *testing.T) (*httptest.Server, *connWatcher) {
	t.Helper()
	w := &connWatcher{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(rw, "abc")
	}))
	w.watch(srv)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, w
}

func readOnce(t *testing.T, s *Store) {
	t.Helper()
	rc, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()
}

// A discarded store's idle connections are closed; the shared pool's are not.
func TestStore_CloseIdleConnections(t *testing.T) {
	t.Run("own pool", func(t *testing.T) {
		srv, w := watchedS3(t)
		s := testStore(srv, &httpClient{std: plainClient(responseHeaderTimeout), slow: plainClient(0)})
		readOnce(t, s)
		s.CloseIdleConnections()
		deadline := time.Now().Add(2 * time.Second)
		for w.closed.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if w.closed.Load() != 1 {
			t.Fatalf("%d connections closed, want 1", w.closed.Load())
		}
	})
	t.Run("shared pool", func(t *testing.T) {
		srv, w := watchedS3(t)
		s := testStore(srv, sharedClient())
		readOnce(t, s)
		s.CloseIdleConnections()
		time.Sleep(100 * time.Millisecond)
		readOnce(t, s)
		if w.closed.Load() != 0 || w.opened.Load() != 1 {
			t.Fatalf("opened %d, closed %d: the shared pool must keep its connection", w.opened.Load(), w.closed.Load())
		}
	})
}

// Once the pool holds a connection per concurrent reader, further rounds of
// the same concurrency dial (next to) nothing; a pool of ten idle
// connections would dial more than twenty a round.
func TestStore_ConcurrentReadsReuseConnections(t *testing.T) {
	const readers = 32
	// The first round's requests are held until all have arrived, so it
	// opens a connection per reader.
	var arrived atomic.Int64
	gate := make(chan struct{})
	w := &connWatcher{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if arrived.Add(1) == readers {
			close(gate)
		}
		select {
		case <-gate:
		case <-time.After(5 * time.Second):
		}
		_, _ = io.WriteString(rw, "abc")
	}))
	w.watch(srv)
	srv.Start()
	t.Cleanup(srv.Close)
	s, err := New(context.Background(), Config{Bucket: "b", Region: "us-east-1", Endpoint: srv.URL, ForcePathStyle: true, AccessKeyID: "x", SecretAccessKey: "y"})
	if err != nil {
		t.Fatal(err)
	}
	round := func() {
		var wg sync.WaitGroup
		errs := make(chan error, readers)
		for range readers {
			wg.Go(func() {
				rc, err := s.Get(context.Background(), "k")
				if err != nil {
					errs <- err
					return
				}
				_, err = io.Copy(io.Discard, rc)
				errs <- errors.Join(err, rc.Close())
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	round()
	if got := w.opened.Load(); got != readers {
		t.Fatalf("warm-up opened %d connections, want %d", got, readers)
	}
	for range 3 {
		round()
	}
	if extra := w.opened.Load() - readers; extra > readers/4 {
		t.Fatalf("%d new connections after the pool was warm, want next to none", extra)
	}
}
