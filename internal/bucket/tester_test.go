package bucket

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	"github.com/kurra-dev/kurra/internal/storage"
)

type fakeTestStore struct {
	probedKey string
	existsErr error
}

func (f *fakeTestStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	panic("unused")
}
func (f *fakeTestStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	panic("unused")
}
func (f *fakeTestStore) Exists(ctx context.Context, key string) (bool, error) {
	f.probedKey = key
	return false, f.existsErr
}
func (f *fakeTestStore) Delete(ctx context.Context, key string) error { panic("unused") }

var _ storage.Store = (*fakeTestStore)(nil)

// fakeCheckedTestStore additionally implements storage.BucketChecker —
// for asserting Tester.Test actually calls BucketExists when the resolved
// store supports it, rather than relying solely on the probe-key Exists
// check a missing bucket can't be reliably distinguished through (see
// storage.BucketChecker's doc — this is the regression case: a
// HeadObject-based probe key check alone reports a nonexistent bucket as
// "not found, no error", the exact false positive a real "Test
// connection" click hit live before BucketExists existed).
type fakeCheckedTestStore struct {
	fakeTestStore
	bucketExistsErr error
	bucketChecked   bool
}

func (f *fakeCheckedTestStore) BucketExists(ctx context.Context) error {
	f.bucketChecked = true
	return f.bucketExistsErr
}

var _ storage.BucketChecker = (*fakeCheckedTestStore)(nil)

func TestTester_Test(t *testing.T) {
	restore := newStore
	defer func() { newStore = restore }()

	t.Run("a reachable bucket reports success even though the probe key never exists", func(t *testing.T) {
		fake := &fakeTestStore{}
		newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, _ ResolvedBucket) (storage.Store, error) {
			return fake, nil
		}
		tester := NewTester(nil, time.Minute)
		b := ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}
		if err := tester.Test(context.Background(), b); err != nil {
			t.Fatalf("Test: %v", err)
		}
		if fake.probedKey != testProbeKey {
			t.Fatalf("probed key %q, want %q", fake.probedKey, testProbeKey)
		}
	})

	t.Run("a broken role/bucket/region surfaces the real error", func(t *testing.T) {
		wantErr := errors.New("AccessDenied: not authorized to perform sts:AssumeRole")
		newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, _ ResolvedBucket) (storage.Store, error) {
			return &fakeTestStore{existsErr: wantErr}, nil
		}
		tester := NewTester(nil, time.Minute)
		b := ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}
		if err := tester.Test(context.Background(), b); !errors.Is(err, wantErr) {
			t.Fatalf("Test: got %v, want %v", err, wantErr)
		}
	})

	t.Run("a nonexistent bucket fails Test even though the probe key's own Exists reports no error — the false positive Test connection hit live before BucketExists existed", func(t *testing.T) {
		wantErr := errors.New("NoSuchBucket: The specified bucket does not exist")
		fake := &fakeCheckedTestStore{bucketExistsErr: wantErr}
		newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, _ ResolvedBucket) (storage.Store, error) {
			return fake, nil
		}
		tester := NewTester(nil, time.Minute)
		b := ResolvedBucket{Bucket: Bucket{Name: "gone", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}
		if err := tester.Test(context.Background(), b); !errors.Is(err, wantErr) {
			t.Fatalf("Test: got %v, want %v", err, wantErr)
		}
		if !fake.bucketChecked {
			t.Fatal("expected Test to call BucketExists")
		}
		if fake.probedKey != "" {
			t.Fatal("expected Test to fail on BucketExists before ever probing a key")
		}
	})

	t.Run("a real, reachable bucket that implements BucketChecker still probes the key afterward", func(t *testing.T) {
		fake := &fakeCheckedTestStore{}
		newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, _ ResolvedBucket) (storage.Store, error) {
			return fake, nil
		}
		tester := NewTester(nil, time.Minute)
		b := ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}
		if err := tester.Test(context.Background(), b); err != nil {
			t.Fatalf("Test: %v", err)
		}
		if !fake.bucketChecked {
			t.Fatal("expected Test to call BucketExists")
		}
		if fake.probedKey != testProbeKey {
			t.Fatalf("probed key %q, want %q", fake.probedKey, testProbeKey)
		}
	})

	t.Run("never reuses a client across calls — each Test builds its own", func(t *testing.T) {
		builds := 0
		newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, _ ResolvedBucket) (storage.Store, error) {
			builds++
			return &fakeTestStore{}, nil
		}
		tester := NewTester(nil, time.Minute)
		b := ResolvedBucket{Bucket: Bucket{Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}
		_ = tester.Test(context.Background(), b)
		_ = tester.Test(context.Background(), b)
		if builds != 2 {
			t.Fatalf("built %d clients across 2 Test calls, want 2 (no caching)", builds)
		}
	})
}
