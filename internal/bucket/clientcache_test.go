package bucket

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"

	"github.com/kurra-dev/kurra/internal/storage"
)

// countingFakeStore is a no-op storage.Store, distinguishable by identity
// (n), used to verify ClientCache.Get returns the same or a different
// instance across calls without needing a real S3/STS dependency.
type countingFakeStore struct{ n int }

func (f *countingFakeStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	panic("unused")
}
func (f *countingFakeStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	panic("unused")
}
func (f *countingFakeStore) Exists(ctx context.Context, key string) (bool, error) { panic("unused") }
func (f *countingFakeStore) Delete(ctx context.Context, key string) error         { panic("unused") }

var _ storage.Store = (*countingFakeStore)(nil)

func TestClientCache_RebuildsOnlyWhenConfigFingerprintChanges(t *testing.T) {
	var built []ResolvedBucket
	next := 0
	restore := newStore
	newStore = func(_ context.Context, _ stscreds.AssumeRoleAPIClient, _ time.Duration, b ResolvedBucket) (storage.Store, error) {
		built = append(built, b)
		next++
		return &countingFakeStore{n: next}, nil
	}
	defer func() { newStore = restore }()

	c := NewClientCache(nil, time.Minute)
	b1 := ResolvedBucket{Bucket: Bucket{TenantID: "t1", Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r", ExternalID: "e1"}}

	s1, err := c.Get(context.Background(), "t1", b1)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	s2, err := c.Get(context.Background(), "t1", b1) // same config -> cached, no rebuild
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if s1 != s2 {
		t.Fatalf("expected the same cached Store for an unchanged config")
	}
	if len(built) != 1 {
		t.Fatalf("built %d stores, want 1 (config unchanged)", len(built))
	}

	b1Changed := b1
	b1Changed.RoleARN = "arn:aws:iam::1:role/different"
	s3, err := c.Get(context.Background(), "t1", b1Changed)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if s3 == s2 {
		t.Fatalf("expected a rebuilt Store after the config's role_arn changed")
	}
	if len(built) != 2 {
		t.Fatalf("built %d stores, want 2 (one rebuild after config change)", len(built))
	}
}
