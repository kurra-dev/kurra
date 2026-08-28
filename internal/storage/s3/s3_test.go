package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

	"github.com/therealgambo/cachegate/internal/storage"
)

// liveConfig returns a Config pointed at a real (local minio, in dev/CI)
// S3-compatible endpoint from CACHEGATE_TEST_S3_*, skipping the test if
// CACHEGATE_TEST_S3_ENDPOINT is unset — mirrors
// internal/ratelimit/valkey/valkey_test.go's CACHEGATE_TEST_VALKEY_ADDR
// pattern. See deploy/docker-compose.dev.yml (make dev-minio).
func liveConfig(t *testing.T) Config {
	t.Helper()
	endpoint := os.Getenv("CACHEGATE_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("CACHEGATE_TEST_S3_ENDPOINT not set")
	}
	return Config{
		Bucket:          os.Getenv("CACHEGATE_TEST_S3_BUCKET"),
		Region:          os.Getenv("CACHEGATE_TEST_S3_REGION"),
		Endpoint:        endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     os.Getenv("CACHEGATE_TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("CACHEGATE_TEST_S3_SECRET_ACCESS_KEY"),
	}
}

func liveStore(t *testing.T) *Store {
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

	url, err := s.PresignGet(ctx, key, time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}

	resp, err := http.Get(url) //nolint:gosec // url is this test's own PresignGet output, not external input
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

// TestStore_PresignPut_ChecksumBindingRejectsMismatchedBody is the one
// claim in this package that needs empirical verification against the
// live backend rather than trust in SDK docs alone — minio's
// checksum-enforcement fidelity vs. real AWS S3 may differ.
func TestStore_PresignPut_ChecksumBindingRejectsMismatchedBody(t *testing.T) {
	s := liveStore(t)
	ctx := context.Background()
	key := t.Name()

	// A syntactically valid SHA-256 hex digest that does NOT match the
	// body actually sent below.
	wrongSHA256Hex := strings.Repeat("0", 64)

	url, err := s.PresignPut(ctx, key, time.Minute, wrongSHA256Hex)
	if err != nil {
		t.Fatalf("PresignPut: %v", err)
	}

	req, err := http.NewRequest(http.MethodPut, url, bytes.NewBufferString("actual-body"))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT presigned URL: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 400 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("PUT with mismatched checksum succeeded (status %d): %s", resp.StatusCode, body)
	}
}

// fakeAssumeRoleClient counts AssumeRole calls, standing in for a real
// sts.Client so TestNewAssumeRole_ReusesCachedCredentials runs fast,
// deterministically, and without any real AWS dependency.
type fakeAssumeRoleClient struct {
	calls int
}

func (f *fakeAssumeRoleClient) AssumeRole(ctx context.Context, params *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	f.calls++
	expires := time.Now().Add(time.Hour)
	return &sts.AssumeRoleOutput{
		Credentials: &ststypes.Credentials{
			AccessKeyId:     strPtr("AKIAFAKE"),
			SecretAccessKey: strPtr("fake-secret"),
			SessionToken:    strPtr("fake-token"),
			Expiration:      &expires,
		},
	}, nil
}

func strPtr(s string) *string { return &s }

// TestNewAssumeRole_ReusesCachedCredentials proves aws.NewCredentialsCache
// (not hand-rolled caching) is doing the refresh-before-expiry work: two
// operations against the returned Store should only trigger one
// sts:AssumeRole call, since the fake's credentials don't expire for an
// hour.
func TestNewAssumeRole_ReusesCachedCredentials(t *testing.T) {
	fake := &fakeAssumeRoleClient{}
	s := NewAssumeRole(AssumeRoleConfig{
		Bucket: "irrelevant", Region: "us-east-1",
		RoleARN:    "arn:aws:iam::123456789012:role/tenant-bucket",
		ExternalID: "cg_ext_test", STSClient: fake,
	})

	ctx := context.Background()
	if _, err := s.PresignGet(ctx, "k1", time.Minute); err != nil {
		t.Fatalf("PresignGet 1: %v", err)
	}
	if _, err := s.PresignGet(ctx, "k2", time.Minute); err != nil {
		t.Fatalf("PresignGet 2: %v", err)
	}

	if fake.calls != 1 {
		t.Fatalf("AssumeRole called %d times, want 1 (aws.NewCredentialsCache should have reused the cached credentials)", fake.calls)
	}
}
