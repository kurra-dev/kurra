package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// liveConfig returns a Config pointed at a real (local rustfs, in dev/CI)
// S3-compatible endpoint from KURRA_TEST_S3_*, skipping the test if
// KURRA_TEST_S3_ENDPOINT is unset — the same live-backend-optional
// pattern other backend-specific test suites in this repo follow. See
// deploy/docker-compose.dev.yml (make dev-deps).
func liveConfig(t testing.TB) Config {
	t.Helper()
	endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("KURRA_TEST_S3_ENDPOINT not set")
	}
	// The test process is the client, and it reaches the endpoint itself.
	return Config{
		Bucket:          os.Getenv("KURRA_TEST_S3_BUCKET"),
		Region:          os.Getenv("KURRA_TEST_S3_REGION"),
		Endpoint:        endpoint,
		PublicEndpoint:  endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
	}
}

func liveStore(t testing.TB) *Store {
	t.Helper()
	s, err := New(context.Background(), liveConfig(t))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestStore_PutGetExists_RoundTrip(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	key := t.Name()

	if exists, _ := s.Exists(ctx, key); exists {
		t.Fatal("expected key to not exist yet")
	}

	n, err := s.Put(ctx, key, bytes.NewBufferString("hello"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if n != 5 {
		t.Fatalf("Put returned %d bytes, want 5", n)
	}

	if exists, err := s.Exists(ctx, key); err != nil || !exists {
		t.Fatalf("Exists: %v, %v", exists, err)
	}

	rc, err := s.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "hello" {
		t.Fatalf("unexpected body: %q", body)
	}

	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if exists, _ := s.Exists(ctx, key); exists {
		t.Fatal("expected key to be gone after Delete")
	}
}

func TestStore_Get_NotFound(t *testing.T) {
	s := liveStore(t)
	if _, err := s.Get(context.Background(), t.Name()+"-missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("got %v, want storage.ErrNotFound", err)
	}
}

func TestStore_Stat(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	key := t.Name()
	t.Cleanup(func() { _ = s.Delete(ctx, key) })

	if _, err := s.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat(missing) err = %v, want storage.ErrNotFound", err)
	}
	if _, err := s.Put(ctx, key, bytes.NewBufferString("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	info, err := s.Stat(ctx, key)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 5 || info.ETag == "" || info.LastModified.IsZero() {
		t.Fatalf("Stat = %+v, want size 5 with an ETag and LastModified", info)
	}
}

func TestStore_Copy(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	src, dst := t.Name()+"/.pending/x y/pkg+1.0.tgz", t.Name()+"/pkg+1.0.tgz"
	t.Cleanup(func() { _ = s.Delete(ctx, src); _ = s.Delete(ctx, dst) })

	if err := s.Copy(ctx, src, dst); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Copy(missing) err = %v, want storage.ErrNotFound", err)
	}
	if _, err := s.Put(ctx, src, bytes.NewBufferString("payload")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := s.Copy(ctx, src, dst); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	rc, err := s.Get(ctx, dst)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if b, _ := io.ReadAll(rc); string(b) != "payload" {
		t.Fatalf("copied content = %q", b)
	}
}

// An object past the single-copy limit is reported as unsupported, and Promote
// then moves it by reading and writing, with the same result.
func TestStore_CopyOverTheLimitFallsBackToReadAndWrite(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	src, dst := t.Name()+"/.pending/abc/big.bin", t.Name()+"/big.bin"
	t.Cleanup(func() { _ = s.Delete(ctx, src); _ = s.Delete(ctx, dst) })
	payload := bytes.Repeat([]byte("0123456789"), 1000)
	if _, err := s.Put(ctx, src, bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}

	prev := maxSingleCopyBytes
	maxSingleCopyBytes = 100
	t.Cleanup(func() { maxSingleCopyBytes = prev })

	if err := s.Copy(ctx, src, dst); !errors.Is(err, storage.ErrCopyUnsupported) {
		t.Fatalf("Copy over the limit: err = %v, want ErrCopyUnsupported", err)
	}
	if ok, _ := s.Exists(ctx, dst); ok {
		t.Fatal("a refused copy left a destination behind")
	}
	if err := storage.Promote(ctx, s, src, dst); err != nil {
		t.Fatalf("Promote over the limit: %v", err)
	}
	rc, err := s.Get(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if got, _ := io.ReadAll(rc); !bytes.Equal(got, payload) {
		t.Fatalf("promoted %d bytes, want %d identical bytes", len(got), len(payload))
	}
	if ok, _ := s.Exists(ctx, src); ok {
		t.Fatal("the staged object was not removed")
	}
}

// TestStore_BucketExists is a live regression check for the false
// positive Tester.Test hit before storage.BucketChecker existed: a
// HeadObject-based key-probe (Exists) alone can't tell "the bucket itself
// doesn't exist" apart from "this particular key doesn't exist" — S3
// returns the same generic 404 either way for a HEAD request, unlike
// PutObject's typed NoSuchBucket. HeadBucket (BucketExists) names no key,
// so it has no such ambiguity.
func TestStore_BucketExists(t *testing.T) {
	cfg := liveConfig(t)

	t.Run("the real configured bucket exists", func(t *testing.T) {
		s, err := New(context.Background(), cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.BucketExists(context.Background()); err != nil {
			t.Fatalf("BucketExists: %v", err)
		}
	})

	t.Run("a bucket name that was never created fails", func(t *testing.T) {
		bogus := cfg
		bogus.Bucket = cfg.Bucket + "-does-not-exist-" + t.Name()
		s, err := New(context.Background(), bogus)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.BucketExists(context.Background()); err == nil {
			t.Fatal("expected BucketExists to fail against a bucket that was never created")
		}
		// Real AWS S3's own well-documented behavior is what motivates
		// BucketChecker in the first place: HeadObject against a missing
		// key in a real, existing bucket, and HeadObject against ANY key
		// in a bucket that doesn't exist at all, both come back as the
		// exact same generic 404 "NotFound" — a HEAD response carries no
		// body to disambiguate, unlike PutObject's typed NoSuchBucket.
		// Whether a given S3-compatible backend happens to also error on
		// the latter (rustfs does, with its own generic 400 here) isn't
		// something BucketExists can rely on — an explicit HeadBucket is
		// the only backend-agnostic way to ask the right question.
		exists, existsErr := s.Exists(context.Background(), "any-key")
		t.Logf("Exists against a nonexistent bucket = (%v, %v) on this backend", exists, existsErr)
	})
}

func TestStore_Delete_AbsentKeyIsNotAnError(t *testing.T) {
	s := liveStore(t)
	if err := s.Delete(context.Background(), t.Name()+"-never-existed"); err != nil {
		t.Fatalf("Delete of an absent key: %v", err)
	}
}

func TestStore_PresignGet_ReturnsWorkingURL(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	key := t.Name()

	if _, err := s.Put(ctx, key, bytes.NewBufferString("presigned-body")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	t.Cleanup(func() { _ = s.Delete(ctx, key) })

	p, err := s.PresignGet(ctx, key, storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}

	resp, err := http.Get(p.URL) //nolint:gosec // the URL is this test's own PresignGet output, not external input
	if err != nil {
		t.Fatalf("GET presigned URL: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET presigned URL: status %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "presigned-body" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestStore_RestrictEndpointToSafeHosts_BlocksLoopback is the regression
// test for security-audit Finding 4 (2026-09-28): a tenant-supplied
// Endpoint (internal/bucket's AuthModeStatic path, RestrictEndpointToSafeHosts:
// true) must be re-validated at dial time, not just once at config-write
// time — closing the DNS-rebinding gap where Endpoint resolves publicly
// when saved but is later re-pointed at an internal address. No live
// network dependency: registry.NewUpstreamHTTPClient()'s safeDialContext
// rejects loopback before ever attempting a TCP connection, so this runs
// unconditionally, not gated on KURRA_TEST_S3_ENDPOINT.
func TestStore_RestrictEndpointToSafeHosts_BlocksLoopback(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket:                      "irrelevant",
		Region:                      "us-east-1",
		Endpoint:                    "http://127.0.0.1:1/kurra-secaudit-should-never-connect",
		ForcePathStyle:              true,
		AccessKeyID:                 "x",
		SecretAccessKey:             "y",
		RestrictEndpointToSafeHosts: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = s.Exists(context.Background(), "any-key")
	if err == nil {
		t.Fatal("expected a loopback Endpoint to be rejected at dial time, got no error")
	}
	if !strings.Contains(err.Error(), "not a safe fetch target") {
		t.Fatalf("expected a netguard dial rejection, got: %v", err)
	}
}

// TestStore_RestrictEndpointToSafeHosts_False_AllowsLoopback confirms
// the operator-level default backend (RestrictEndpointToSafeHosts left
// at its zero value, false) is unaffected by the fix above — its
// Endpoint is trusted config and routinely names host.docker.internal/
// localhost in local dev and self-hosted docker-compose. Uses the same
// unreachable loopback address as the test above; the point here is
// that dialing is actually ATTEMPTED (a real connection error, not a
// netguard rejection), proving the safe client isn't wired in for this
// path.
func TestStore_RestrictEndpointToSafeHosts_False_AllowsLoopback(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket:          "irrelevant",
		Region:          "us-east-1",
		Endpoint:        "http://127.0.0.1:1/kurra-secaudit-should-attempt-connect",
		ForcePathStyle:  true,
		AccessKeyID:     "x",
		SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = s.Exists(context.Background(), "any-key")
	if err == nil {
		t.Fatal("expected a connection error against an unreachable port, got no error")
	}
	if strings.Contains(err.Error(), "not a safe fetch target") {
		t.Fatalf("operator-level default backend must never be netguard-restricted, got: %v", err)
	}
}

func TestStore_PresignGet_UsesPublicEndpoint(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket:          "b",
		Region:          "us-east-1",
		Endpoint:        "http://rustfs:9000",
		PublicEndpoint:  "http://localhost:9000",
		ForcePathStyle:  true,
		AccessKeyID:     "x",
		SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !strings.HasPrefix(p.URL, "http://localhost:9000/b/k?") {
		t.Fatalf("presigned URL should use the public endpoint, got %s", p.URL)
	}
	if p.Host != "localhost:9000" || s.PresignHost() != "localhost:9000" {
		t.Fatalf("Presigned.Host = %q, PresignHost = %q; want localhost:9000", p.Host, s.PresignHost())
	}
}

func TestStore_PresignHost(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"the endpoint when there is no public endpoint", Config{Endpoint: "http://rustfs:9000"}, "rustfs:9000"},
		{"the public endpoint when set", Config{Endpoint: "http://rustfs:9000", PublicEndpoint: "https://storage.example.com"}, "storage.example.com"},
		{"AWS's regional endpoint when neither is set", Config{Region: "eu-west-2"}, "s3.eu-west-2.amazonaws.com"},
		{"us-east-1 when there is no region either", Config{}, "s3.us-east-1.amazonaws.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.Bucket, tt.cfg.AccessKeyID, tt.cfg.SecretAccessKey = "b", "x", "y"
			s, err := New(context.Background(), tt.cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := s.PresignHost(); got != tt.want {
				t.Fatalf("PresignHost = %q, want %q", got, tt.want)
			}
		})
	}
}

// Without a public endpoint nothing says clients can reach the bucket, so the
// store does not presign, on a custom endpoint or on AWS's own.
func TestStore_DoesNotPresignWithoutPublicEndpoint(t *testing.T) {
	for name, cfg := range map[string]Config{
		"custom endpoint": {Endpoint: "http://rustfs:9000", ForcePathStyle: true},
		"AWS endpoint":    {},
	} {
		t.Run(name, func(t *testing.T) {
			cfg.Bucket, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey = "b", "us-east-1", "x", "y"
			s, err := New(context.Background(), cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if s.CanPresign() {
				t.Fatal("CanPresign = true without a public endpoint")
			}
			if _, ok := storage.PresignerOf(s); ok {
				t.Fatal("PresignerOf accepted a store without a public endpoint")
			}
			if p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: time.Minute}); err == nil || p.URL != "" {
				t.Fatalf("PresignGet = %q, %v; want an error and no URL", p.URL, err)
			}
		})
	}
}

// A public endpoint equal to the endpoint presigns for that address.
func TestStore_PresignsForEndpointNamedAsPublic(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket: "b", Region: "us-east-1", Endpoint: "http://rustfs:9000", PublicEndpoint: "http://rustfs:9000",
		ForcePathStyle: true, AccessKeyID: "x", SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, ok := storage.PresignerOf(s); !ok {
		t.Fatal("PresignerOf refused a store with a public endpoint")
	}
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !strings.HasPrefix(p.URL, "http://rustfs:9000/b/k?") || p.Host != "rustfs:9000" {
		t.Fatalf("got URL %s host %q, want the endpoint's", p.URL, p.Host)
	}
}

// Response overrides are signed into the URL, so S3 cannot be asked for
// other headers than the ones kurra chose.
func TestStore_PresignGet_SignsResponseOverrides(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket: "b", Region: "us-east-1", Endpoint: "http://rustfs:9000", PublicEndpoint: "http://rustfs:9000",
		ForcePathStyle: true, AccessKeyID: "x", SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{
		TTL:                        time.Minute,
		ResponseContentType:        "text/plain",
		ResponseContentDisposition: `attachment; filename="k.txt"`,
	})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("response-content-type"); got != "text/plain" {
		t.Fatalf("response-content-type = %q", got)
	}
	if got := u.Query().Get("response-content-disposition"); got != `attachment; filename="k.txt"` {
		t.Fatalf("response-content-disposition = %q", got)
	}
}

// An owner-approved private endpoint still can't reach loopback.
func TestStore_AllowPrivateEndpoint_StillBlocksLoopback(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket:                      "b",
		Region:                      "us-east-1",
		Endpoint:                    "http://127.0.0.1:1/x",
		ForcePathStyle:              true,
		AccessKeyID:                 "x",
		SecretAccessKey:             "y",
		RestrictEndpointToSafeHosts: true,
		AllowPrivateEndpoint:        true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = s.Exists(context.Background(), "k")
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected a dial block, got: %v", err)
	}
}
