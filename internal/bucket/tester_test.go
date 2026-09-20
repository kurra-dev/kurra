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

func TestTester_Test(t *testing.T) {
	restore := newAssumeRoleStore
	defer func() { newAssumeRoleStore = restore }()

	t.Run("a reachable bucket reports success even though the probe key never exists", func(t *testing.T) {
		fake := &fakeTestStore{}
		newAssumeRoleStore = func(_ stscreds.AssumeRoleAPIClient, _ time.Duration, _ Bucket) storage.Store {
			return fake
		}
		tester := NewTester(nil, time.Minute)
		if err := tester.Test(context.Background(), Bucket{Bucket: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}); err != nil {
			t.Fatalf("Test: %v", err)
		}
		if fake.probedKey != testProbeKey {
			t.Fatalf("probed key %q, want %q", fake.probedKey, testProbeKey)
		}
	})

	t.Run("a broken role/bucket/region surfaces the real error", func(t *testing.T) {
		wantErr := errors.New("AccessDenied: not authorized to perform sts:AssumeRole")
		newAssumeRoleStore = func(_ stscreds.AssumeRoleAPIClient, _ time.Duration, _ Bucket) storage.Store {
			return &fakeTestStore{existsErr: wantErr}
		}
		tester := NewTester(nil, time.Minute)
		if err := tester.Test(context.Background(), Bucket{Bucket: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}); !errors.Is(err, wantErr) {
			t.Fatalf("Test: got %v, want %v", err, wantErr)
		}
	})

	t.Run("never reuses a client across calls — each Test builds its own", func(t *testing.T) {
		builds := 0
		newAssumeRoleStore = func(_ stscreds.AssumeRoleAPIClient, _ time.Duration, _ Bucket) storage.Store {
			builds++
			return &fakeTestStore{}
		}
		tester := NewTester(nil, time.Minute)
		b := Bucket{Bucket: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}
		_ = tester.Test(context.Background(), b)
		_ = tester.Test(context.Background(), b)
		if builds != 2 {
			t.Fatalf("built %d clients across 2 Test calls, want 2 (no caching)", builds)
		}
	})
}
