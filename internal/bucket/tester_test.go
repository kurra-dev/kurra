package bucket

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// probeStore is an in-memory store that presigns to a configured URL and
// reports whether its bucket exists, recording how it was used.
type probeStore struct {
	*memstore.Store

	probeURL   string
	presignErr error
	bucketErr  error
	getErr     error

	bucketChecked bool
	presigns      []storage.PresignOptions
}

func newProbeStore(probeURL string) *probeStore {
	return &probeStore{Store: memstore.New(), probeURL: probeURL}
}

func (s *probeStore) BucketExists(context.Context) error {
	s.bucketChecked = true
	return s.bucketErr
}

func (s *probeStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return s.Store.Get(ctx, key)
}

func (s *probeStore) PresignGet(_ context.Context, _ string, opts storage.PresignOptions) (storage.Presigned, error) {
	s.presigns = append(s.presigns, opts)
	if s.presignErr != nil {
		return storage.Presigned{}, s.presignErr
	}
	host := strings.TrimPrefix(strings.TrimPrefix(s.probeURL, "https://"), "http://")
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	return storage.Presigned{URL: s.probeURL, ExpiresAt: time.Now().Add(opts.TTL), Host: host}, nil
}

var (
	_ storage.Presigner     = (*probeStore)(nil)
	_ storage.BucketChecker = (*probeStore)(nil)
)

// useStore makes newStore build store and records what it was asked to build.
type storeCall struct {
	sts        STSSource
	presignTTL time.Duration
	bucket     ResolvedBucket
}

func useStore(t *testing.T, store storage.Store) *[]storeCall {
	t.Helper()
	var calls []storeCall
	restore := newStore
	t.Cleanup(func() { newStore = restore })
	newStore = func(_ context.Context, src STSSource, ttl time.Duration, b ResolvedBucket) (storage.Store, error) {
		calls = append(calls, storeCall{src, ttl, b})
		return store, nil
	}
	return &calls
}

var testBucket = ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}

// s3Server answers every request with status and an S3 XML error body for
// code (or body verbatim when code is empty).
func s3Server(t *testing.T, status int, code, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		if code != "" {
			body = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>` + code + `</Code><Message>m</Message></Error>`
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestTester(client *http.Client) *tester {
	return &tester{presignTTL: time.Minute, httpClient: client}
}

func TestTester_Test_EndpointChecks(t *testing.T) {
	ctx := context.Background()

	t.Run("a nonexistent bucket fails before anything is read or written", func(t *testing.T) {
		wantErr := errors.New("NoSuchBucket: The specified bucket does not exist")
		store := newProbeStore("")
		store.bucketErr = wantErr
		useStore(t, store)

		res := newTestTester(nil).Test(ctx, "t1", testBucket)
		if !errors.Is(res.EndpointErr, wantErr) {
			t.Fatalf("EndpointErr = %v, want %v", res.EndpointErr, wantErr)
		}
		if !store.bucketChecked {
			t.Fatal("BucketExists was not called")
		}
		if store.Len() != 0 {
			t.Fatal("a marker was written into a bucket that failed its check")
		}
		if res.Public.Status != PublicNotChecked {
			t.Fatalf("public status = %q, want not_checked", res.Public.Status)
		}
	})

	t.Run("a store that cannot be built is reported and leaves the public check unrun", func(t *testing.T) {
		wantErr := errors.New("this deployment cannot assume AWS roles")
		restore := newStore
		t.Cleanup(func() { newStore = restore })
		newStore = func(context.Context, STSSource, time.Duration, ResolvedBucket) (storage.Store, error) {
			return nil, wantErr
		}
		res := newTestTester(nil).Test(ctx, "t1", testBucket)
		if !errors.Is(res.EndpointErr, wantErr) || res.Public.Status != PublicNotChecked || res.CanPresign {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("an unreadable marker is an endpoint error", func(t *testing.T) {
		wantErr := errors.New("AccessDenied")
		store := newProbeStore("")
		store.getErr = wantErr
		useStore(t, store)
		if res := newTestTester(nil).Test(ctx, "t1", testBucket); !errors.Is(res.EndpointErr, wantErr) {
			t.Fatalf("EndpointErr = %v, want %v", res.EndpointErr, wantErr)
		}
	})

	t.Run("a bucket without a marker gets this tenant's", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "")
		store := newProbeStore(srv.URL)
		useStore(t, store)

		newTestTester(srv.Client()).Test(ctx, "tenant-1", testBucket)

		owner, found, err := ReadMarker(ctx, store)
		if err != nil || !found || owner != "tenant-1" {
			t.Fatalf("marker = %q, %v, %v; want tenant-1 written", owner, found, err)
		}
	})

	t.Run("a marker naming this tenant passes and is left alone", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "tenant-1")
		store := newProbeStore(srv.URL)
		if _, err := store.Put(ctx, MarkerKey, strings.NewReader("tenant-1\n")); err != nil {
			t.Fatal(err)
		}
		before, _ := store.Stat(ctx, MarkerKey)
		useStore(t, store)

		res := newTestTester(srv.Client()).Test(ctx, "tenant-1", testBucket)
		if res.EndpointErr != nil {
			t.Fatalf("EndpointErr = %v", res.EndpointErr)
		}
		after, _ := store.Stat(ctx, MarkerKey)
		if !after.LastModified.Equal(before.LastModified) {
			t.Fatal("an existing marker was rewritten")
		}
	})

	t.Run("a marker naming another tenant is refused and not overwritten", func(t *testing.T) {
		store := newProbeStore("http://127.0.0.1:1/never-fetched")
		if _, err := store.Put(ctx, MarkerKey, strings.NewReader("someone-else")); err != nil {
			t.Fatal(err)
		}
		useStore(t, store)

		res := newTestTester(nil).Test(ctx, "tenant-1", testBucket)
		if !errors.Is(res.EndpointErr, ErrMarkerMismatch) {
			t.Fatalf("EndpointErr = %v, want ErrMarkerMismatch", res.EndpointErr)
		}
		if owner, _, _ := ReadMarker(ctx, store); owner != "someone-else" {
			t.Fatalf("marker is now %q: another tenant's marker was overwritten", owner)
		}
		if res.Public.Status != PublicNotChecked || len(store.presigns) != 0 {
			t.Fatalf("a bucket that belongs to another tenant was probed: %+v", res.Public)
		}
	})

	t.Run("the store is built from the tester's own settings", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "t1")
		calls := useStore(t, newProbeStore(srv.URL))
		src := StaticSTS{}
		tt := &tester{sts: src, presignTTL: 7 * time.Minute, httpClient: srv.Client()}
		b := testBucket
		b.PublicEndpoint = "https://storage.example.com"
		tt.Test(ctx, "t1", b)
		if len(*calls) != 1 {
			t.Fatalf("built %d stores, want 1", len(*calls))
		}
		got := (*calls)[0]
		if got.sts != src || got.presignTTL != 7*time.Minute || got.bucket.PublicEndpoint != b.PublicEndpoint {
			t.Fatalf("newStore got %+v", got)
		}
	})

	t.Run("never reuses a client across calls", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "t1")
		calls := useStore(t, newProbeStore(srv.URL))
		tt := newTestTester(srv.Client())
		tt.Test(ctx, "t1", testBucket)
		tt.Test(ctx, "t1", testBucket)
		if len(*calls) != 2 {
			t.Fatalf("built %d clients across 2 Test calls, want 2", len(*calls))
		}
	})

	t.Run("a store that cannot presign has no public check", func(t *testing.T) {
		useStore(t, memstore.New())
		res := newTestTester(nil).Test(ctx, "t1", testBucket)
		if res.EndpointErr != nil {
			t.Fatalf("EndpointErr = %v", res.EndpointErr)
		}
		if res.CanPresign || res.Public.Status != PublicCannotPresign {
			t.Fatalf("CanPresign = %v, public = %q; want false, cannot_presign", res.CanPresign, res.Public.Status)
		}
	})
}

func TestTester_Test_PublicCheck(t *testing.T) {
	ctx := context.Background()

	run := func(t *testing.T, store *probeStore, client *http.Client) TestResult {
		t.Helper()
		useStore(t, store)
		res := newTestTester(client).Test(ctx, "tenant-1", testBucket)
		if res.EndpointErr != nil {
			t.Fatalf("EndpointErr = %v", res.EndpointErr)
		}
		if !res.CanPresign {
			t.Fatal("CanPresign = false")
		}
		return res
	}

	t.Run("a URL that serves the tenant's marker is ok, and a probe URL is returned", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "tenant-1\n")
		store := newProbeStore(srv.URL + "/probe?sig=x")
		res := run(t, store, srv.Client())
		if res.Public.Status != PublicOK {
			t.Fatalf("status = %q (%s), want ok", res.Public.Status, res.Public.Detail)
		}
		if res.Public.ProbeURL != srv.URL+"/probe?sig=x" || res.Public.Host != strings.TrimPrefix(srv.URL, "http://") {
			t.Fatalf("probe = %q host %q", res.Public.ProbeURL, res.Public.Host)
		}
		if d := time.Until(res.Public.ProbeExpiresAt); d <= 0 || d > ProbeTTL {
			t.Fatalf("ProbeExpiresAt in %v, want within ProbeTTL", d)
		}
		if len(store.presigns) != 1 || store.presigns[0].TTL != ProbeTTL || store.presigns[0].ResponseContentType != "text/plain" {
			t.Fatalf("probe presigned with %+v", store.presigns)
		}
	})

	t.Run("a URL that serves some other content is an error", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "<html>a captive portal</html>")
		res := run(t, newProbeStore(srv.URL), srv.Client())
		if res.Public.Status != PublicError {
			t.Fatalf("status = %q, want error", res.Public.Status)
		}
	})

	tests := []struct {
		name       string
		status     int
		code, body string
		want       PublicStatus
		wantDetail string
	}{
		{"SignatureDoesNotMatch", http.StatusForbidden, "SignatureDoesNotMatch", "", PublicSignatureMismatch, "SignatureDoesNotMatch"},
		{"AccessDenied", http.StatusForbidden, "AccessDenied", "", PublicAccessDenied, "AccessDenied"},
		{"another S3 error", http.StatusNotFound, "NoSuchKey", "", PublicError, "NoSuchKey"},
		{"a non-S3 error", http.StatusBadGateway, "", "bad gateway", PublicError, "HTTP 502"},
		{"an empty error", http.StatusInternalServerError, "", "", PublicError, "HTTP 500"},
	}
	for _, tt := range tests {
		t.Run("a "+tt.name+" response", func(t *testing.T) {
			srv := s3Server(t, tt.status, tt.code, tt.body)
			res := run(t, newProbeStore(srv.URL), srv.Client())
			if res.Public.Status != tt.want || res.Public.Detail != tt.wantDetail {
				t.Fatalf("status = %q detail = %q, want %q %q", res.Public.Status, res.Public.Detail, tt.want, tt.wantDetail)
			}
		})
	}

	t.Run("a TLS endpoint whose certificate is not trusted is a tls_error", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "tenant-1")
		}))
		t.Cleanup(srv.Close)
		// A client with the system roots only, as kurra's own has.
		res := run(t, newProbeStore(srv.URL), &http.Client{})
		if res.Public.Status != PublicTLSError {
			t.Fatalf("status = %q (%s), want tls_error", res.Public.Status, res.Public.Detail)
		}
	})

	t.Run("a TLS endpoint with a trusted certificate is ok", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "tenant-1")
		}))
		t.Cleanup(srv.Close)
		res := run(t, newProbeStore(srv.URL), srv.Client())
		if res.Public.Status != PublicOK {
			t.Fatalf("status = %q (%s), want ok", res.Public.Status, res.Public.Detail)
		}
	})

	t.Run("a host name that does not resolve is a dns_error or unreachable", func(t *testing.T) {
		res := run(t, newProbeStore("http://kurra-no-such-host.invalid/probe"), &http.Client{Timeout: 5 * time.Second})
		// A sandbox without a resolver reports a plain dial failure.
		if res.Public.Status != PublicDNSError && res.Public.Status != PublicUnreachable {
			t.Fatalf("status = %q (%s), want dns_error or unreachable", res.Public.Status, res.Public.Detail)
		}
	})

	t.Run("a closed port is unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		res := run(t, newProbeStore(url), &http.Client{Timeout: 5 * time.Second})
		if res.Public.Status != PublicUnreachable {
			t.Fatalf("status = %q (%s), want unreachable", res.Public.Status, res.Public.Detail)
		}
	})

	t.Run("an endpoint that does not answer in time is a timeout", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		t.Cleanup(func() { close(release); srv.Close() })
		res := run(t, newProbeStore(srv.URL), &http.Client{Timeout: 100 * time.Millisecond})
		if res.Public.Status != PublicTimeout {
			t.Fatalf("status = %q (%s), want timeout", res.Public.Status, res.Public.Detail)
		}
	})

	t.Run("a failure to presign is an error and the URL is never fetched", func(t *testing.T) {
		store := newProbeStore("http://127.0.0.1:1/never-fetched")
		store.presignErr = errors.New("no credentials")
		res := run(t, store, nil)
		if res.Public.Status != PublicError || res.Public.Detail != "presign failed" || res.Public.ProbeURL != "" {
			t.Fatalf("public = %+v", res.Public)
		}
	})

	t.Run("kurra's own client refuses a loopback public endpoint", func(t *testing.T) {
		srv := s3Server(t, http.StatusOK, "", "tenant-1")
		for _, allowPrivate := range []bool{false, true} {
			store := newProbeStore(srv.URL)
			useStore(t, store)
			b := testBucket
			b.AllowPrivateEndpoint = allowPrivate
			res := newTestTester(nil).Test(ctx, "tenant-1", b)
			if res.Public.Status != PublicUnreachable {
				t.Fatalf("allowPrivate=%v: status = %q (%s), want unreachable: the probe must obey the same dial guard as every other outbound fetch", allowPrivate, res.Public.Status, res.Public.Detail)
			}
		}
	})
}

func TestTester_VerifyMarker(t *testing.T) {
	ctx := context.Background()

	t.Run("a marker naming the tenant verifies", func(t *testing.T) {
		store := newProbeStore("")
		_ = WriteMarker(ctx, store, "t1")
		useStore(t, store)
		if err := newTestTester(nil).VerifyMarker(ctx, "t1", testBucket); err != nil {
			t.Fatalf("VerifyMarker: %v", err)
		}
	})

	t.Run("no marker means this is not the bucket the tenant has been using", func(t *testing.T) {
		useStore(t, newProbeStore(""))
		if err := newTestTester(nil).VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, ErrMarkerMissing) {
			t.Fatalf("VerifyMarker = %v, want ErrMarkerMissing", err)
		}
	})

	t.Run("another tenant's marker", func(t *testing.T) {
		store := newProbeStore("")
		_ = WriteMarker(ctx, store, "t2")
		useStore(t, store)
		if err := newTestTester(nil).VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, ErrMarkerMismatch) {
			t.Fatalf("VerifyMarker = %v, want ErrMarkerMismatch", err)
		}
	})

	t.Run("a read error is passed through", func(t *testing.T) {
		wantErr := errors.New("AccessDenied")
		store := newProbeStore("")
		store.getErr = wantErr
		useStore(t, store)
		if err := newTestTester(nil).VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, wantErr) {
			t.Fatalf("VerifyMarker = %v, want %v", err, wantErr)
		}
	})

	t.Run("a store that cannot be built is passed through", func(t *testing.T) {
		wantErr := errors.New("cannot build")
		restore := newStore
		t.Cleanup(func() { newStore = restore })
		newStore = func(context.Context, STSSource, time.Duration, ResolvedBucket) (storage.Store, error) {
			return nil, wantErr
		}
		if err := newTestTester(nil).VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, wantErr) {
			t.Fatalf("VerifyMarker = %v, want %v", err, wantErr)
		}
	})

	t.Run("it never writes a marker", func(t *testing.T) {
		store := newProbeStore("")
		useStore(t, store)
		_ = newTestTester(nil).VerifyMarker(ctx, "t1", testBucket)
		if store.Len() != 0 {
			t.Fatal("VerifyMarker wrote to the bucket")
		}
	})
}

func TestMarker_RoundTrip(t *testing.T) {
	ctx := context.Background()
	store := memstore.New()
	if _, found, err := ReadMarker(ctx, store); found || err != nil {
		t.Fatalf("ReadMarker on an empty bucket = %v, %v", found, err)
	}
	if err := WriteMarker(ctx, store, "tenant-1"); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}
	if owner, found, err := ReadMarker(ctx, store); err != nil || !found || owner != "tenant-1" {
		t.Fatalf("ReadMarker = %q, %v, %v", owner, found, err)
	}
	// Whitespace around the ID, as an operator editing the object by hand
	// might leave it, is ignored.
	_, _ = store.Put(ctx, MarkerKey, strings.NewReader("  tenant-2\n"))
	if owner, _, _ := ReadMarker(ctx, store); owner != "tenant-2" {
		t.Fatalf("ReadMarker = %q, want tenant-2", owner)
	}
	if MarkerKey != ".kurra/tenant" {
		t.Fatalf("MarkerKey = %q: the marker's location is part of how buckets are recognised", MarkerKey)
	}
}
