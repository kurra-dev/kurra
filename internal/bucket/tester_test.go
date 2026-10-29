package bucket

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
	newStore = func(_ context.Context, src STSSource, o storeOptions, b ResolvedBucket) (storage.Store, error) {
		calls = append(calls, storeCall{src, o.presignTTL, b})
		return store, nil
	}
	return &calls
}

var testBucket = ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}

func newTestTester() *tester {
	return &tester{presignTTL: time.Minute}
}

func TestTester_Test_EndpointChecks(t *testing.T) {
	ctx := context.Background()

	t.Run("a nonexistent bucket fails before anything is read or written", func(t *testing.T) {
		wantErr := errors.New("NoSuchBucket: The specified bucket does not exist")
		store := newProbeStore("")
		store.bucketErr = wantErr
		useStore(t, store)

		res := newTestTester().Test(ctx, "t1", testBucket)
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
		newStore = func(context.Context, STSSource, storeOptions, ResolvedBucket) (storage.Store, error) {
			return nil, wantErr
		}
		res := newTestTester().Test(ctx, "t1", testBucket)
		if !errors.Is(res.EndpointErr, wantErr) || res.Public.Status != PublicNotChecked || res.CanPresign {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("an unreadable marker is an endpoint error", func(t *testing.T) {
		wantErr := errors.New("AccessDenied")
		store := newProbeStore("")
		store.getErr = wantErr
		useStore(t, store)
		if res := newTestTester().Test(ctx, "t1", testBucket); !errors.Is(res.EndpointErr, wantErr) {
			t.Fatalf("EndpointErr = %v, want %v", res.EndpointErr, wantErr)
		}
	})

	t.Run("a bucket without a marker gets this tenant's", func(t *testing.T) {
		store := newProbeStore("https://storage.example.com/probe")
		useStore(t, store)

		newTestTester().Test(ctx, "tenant-1", testBucket)

		owner, found, err := ReadMarker(ctx, store)
		if err != nil || !found || owner != "tenant-1" {
			t.Fatalf("marker = %q, %v, %v; want tenant-1 written", owner, found, err)
		}
	})

	t.Run("a marker naming this tenant passes and is left alone", func(t *testing.T) {
		store := newProbeStore("https://storage.example.com/probe")
		if _, err := store.Put(ctx, MarkerKey, strings.NewReader("tenant-1\n")); err != nil {
			t.Fatal(err)
		}
		before, _ := store.Stat(ctx, MarkerKey)
		useStore(t, store)

		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if res.EndpointErr != nil {
			t.Fatalf("EndpointErr = %v", res.EndpointErr)
		}
		after, _ := store.Stat(ctx, MarkerKey)
		if !after.LastModified.Equal(before.LastModified) {
			t.Fatal("an existing marker was rewritten")
		}
	})

	t.Run("a marker naming another tenant is refused and not overwritten", func(t *testing.T) {
		store := newProbeStore("http://127.0.0.1:1/never-signed")
		if _, err := store.Put(ctx, MarkerKey, strings.NewReader("someone-else")); err != nil {
			t.Fatal(err)
		}
		useStore(t, store)

		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if !errors.Is(res.EndpointErr, ErrMarkerMismatch) {
			t.Fatalf("EndpointErr = %v, want ErrMarkerMismatch", res.EndpointErr)
		}
		if owner, _, _ := ReadMarker(ctx, store); owner != "someone-else" {
			t.Fatalf("marker is now %q: another tenant's marker was overwritten", owner)
		}
		if res.Public.Status != PublicNotChecked || len(store.presigns) != 0 {
			t.Fatalf("a bucket that belongs to another tenant got a probe URL: %+v", res.Public)
		}
	})

	t.Run("the store is built from the tester's own settings", func(t *testing.T) {
		calls := useStore(t, newProbeStore("https://storage.example.com/probe"))
		src := StaticSTS{}
		tt := &tester{sts: src, presignTTL: 7 * time.Minute}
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
		calls := useStore(t, newProbeStore("https://storage.example.com/probe"))
		tt := newTestTester()
		tt.Test(ctx, "t1", testBucket)
		tt.Test(ctx, "t1", testBucket)
		if len(*calls) != 2 {
			t.Fatalf("built %d clients across 2 Test calls, want 2", len(*calls))
		}
	})

	t.Run("a store that cannot presign has no public check", func(t *testing.T) {
		useStore(t, memstore.New())
		res := newTestTester().Test(ctx, "t1", testBucket)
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

	t.Run("a probe URL is signed for the public host", func(t *testing.T) {
		store := newProbeStore("https://storage.example.com/b/.kurra/tenant?sig=x")
		useStore(t, store)
		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if res.EndpointErr != nil || !res.CanPresign {
			t.Fatalf("EndpointErr = %v, CanPresign = %v", res.EndpointErr, res.CanPresign)
		}
		if res.Public.Status != PublicSigned || res.Public.Host != "storage.example.com" || res.Public.ProbeURL != store.probeURL {
			t.Fatalf("public = %+v", res.Public)
		}
		if d := time.Until(res.Public.ProbeExpiresAt); d <= 0 || d > ProbeTTL {
			t.Fatalf("ProbeExpiresAt in %v, want within ProbeTTL", d)
		}
		if len(store.presigns) != 1 || store.presigns[0].TTL != ProbeTTL || store.presigns[0].ResponseContentType != "text/plain" {
			t.Fatalf("probe presigned with %+v", store.presigns)
		}
	})

	t.Run("kurra never requests the signed URL", func(t *testing.T) {
		// The network between clients and storage is not kurra's to judge: a
		// public address that only client networks reach must not change the
		// result, and kurra must not dial it at all.
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
		t.Cleanup(srv.Close)
		useStore(t, newProbeStore(srv.URL+"/probe"))

		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if res.Public.Status != PublicSigned {
			t.Fatalf("status = %q, want signed", res.Public.Status)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("the public endpoint was requested %d times", n)
		}
	})

	t.Run("an unresolvable public host does not change the result", func(t *testing.T) {
		useStore(t, newProbeStore("https://kurra-no-such-host.invalid/probe"))
		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if res.EndpointErr != nil || res.Public.Status != PublicSigned {
			t.Fatalf("EndpointErr = %v, public = %+v", res.EndpointErr, res.Public)
		}
	})

	t.Run("a failure to sign is an error with no probe URL", func(t *testing.T) {
		store := newProbeStore("http://127.0.0.1:1/never-signed")
		store.presignErr = errors.New("no credentials")
		useStore(t, store)
		res := newTestTester().Test(ctx, "tenant-1", testBucket)
		if res.Public.Status != PublicError || res.Public.Detail != "presign failed" || res.Public.ProbeURL != "" {
			t.Fatalf("public = %+v", res.Public)
		}
	})
}

func TestTester_VerifyMarker(t *testing.T) {
	ctx := context.Background()

	t.Run("a marker naming the tenant verifies", func(t *testing.T) {
		store := newProbeStore("")
		_ = WriteMarker(ctx, store, "t1")
		useStore(t, store)
		if err := newTestTester().VerifyMarker(ctx, "t1", testBucket); err != nil {
			t.Fatalf("VerifyMarker: %v", err)
		}
	})

	t.Run("no marker means this is not the bucket the tenant has been using", func(t *testing.T) {
		useStore(t, newProbeStore(""))
		if err := newTestTester().VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, ErrMarkerMissing) {
			t.Fatalf("VerifyMarker = %v, want ErrMarkerMissing", err)
		}
	})

	t.Run("another tenant's marker", func(t *testing.T) {
		store := newProbeStore("")
		_ = WriteMarker(ctx, store, "t2")
		useStore(t, store)
		if err := newTestTester().VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, ErrMarkerMismatch) {
			t.Fatalf("VerifyMarker = %v, want ErrMarkerMismatch", err)
		}
	})

	t.Run("a read error is passed through", func(t *testing.T) {
		wantErr := errors.New("AccessDenied")
		store := newProbeStore("")
		store.getErr = wantErr
		useStore(t, store)
		if err := newTestTester().VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, wantErr) {
			t.Fatalf("VerifyMarker = %v, want %v", err, wantErr)
		}
	})

	t.Run("a store that cannot be built is passed through", func(t *testing.T) {
		wantErr := errors.New("cannot build")
		restore := newStore
		t.Cleanup(func() { newStore = restore })
		newStore = func(context.Context, STSSource, storeOptions, ResolvedBucket) (storage.Store, error) {
			return nil, wantErr
		}
		if err := newTestTester().VerifyMarker(ctx, "t1", testBucket); !errors.Is(err, wantErr) {
			t.Fatalf("VerifyMarker = %v, want %v", err, wantErr)
		}
	})

	t.Run("it never writes a marker", func(t *testing.T) {
		store := newProbeStore("")
		useStore(t, store)
		_ = newTestTester().VerifyMarker(ctx, "t1", testBucket)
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
