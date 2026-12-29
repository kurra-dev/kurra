package bucket

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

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
	newStore = func(_ context.Context, _ STSSource, _ storeOptions, b ResolvedBucket) (storage.Store, error) {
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

// Every setting that changes where or how kurra reaches the bucket rebuilds
// the cached store.
func TestClientCache_RebuildsOnEachConnectionSetting(t *testing.T) {
	base := ResolvedBucket{Bucket: Bucket{
		TenantID: "t1", Name: "b", Region: "us-east-1", AuthMode: AuthModeStatic,
		Endpoint: "http://rustfs:9000", AccessKeyID: "k", RoleARN: "r", ExternalID: "e",
	}, SecretAccessKey: "s"}
	changes := map[string]func(*ResolvedBucket){
		"auth mode":       func(b *ResolvedBucket) { b.AuthMode = AuthModeAssumeRole },
		"name":            func(b *ResolvedBucket) { b.Name = "other" },
		"region":          func(b *ResolvedBucket) { b.Region = "eu-west-2" },
		"endpoint":        func(b *ResolvedBucket) { b.Endpoint = "http://rustfs:9001" },
		"public endpoint": func(b *ResolvedBucket) { b.PublicEndpoint = "https://storage.example.com" },
		"path style":      func(b *ResolvedBucket) { b.ForcePathStyle = true },
		"private ok":      func(b *ResolvedBucket) { b.AllowPrivateEndpoint = true },
		"role":            func(b *ResolvedBucket) { b.RoleARN = "other" },
		"external id":     func(b *ResolvedBucket) { b.ExternalID = "other" },
		"access key":      func(b *ResolvedBucket) { b.AccessKeyID = "other" },
		"secret":          func(b *ResolvedBucket) { b.SecretAccessKey = "other" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			builds := 0
			restore := newStore
			t.Cleanup(func() { newStore = restore })
			newStore = func(context.Context, STSSource, storeOptions, ResolvedBucket) (storage.Store, error) {
				builds++
				return &countingFakeStore{n: builds}, nil
			}
			c := NewClientCache(nil, time.Minute)
			changed := base
			change(&changed)
			if _, err := c.Get(context.Background(), "t1", base); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Get(context.Background(), "t1", changed); err != nil {
				t.Fatal(err)
			}
			if builds != 2 {
				t.Fatalf("built %d stores after the %s changed, want 2", builds, name)
			}
		})
	}
}

func TestClientCache_PassesItsSettingsToTheStoreBuilder(t *testing.T) {
	src := StaticSTS{}
	var gotSTS STSSource
	var got storeOptions
	restore := newStore
	t.Cleanup(func() { newStore = restore })
	newStore = func(_ context.Context, s STSSource, o storeOptions, _ ResolvedBucket) (storage.Store, error) {
		gotSTS, got = s, o
		return &countingFakeStore{}, nil
	}
	if _, err := NewClientCache(src, 9*time.Minute, WithStorageReadIdleTimeout(7*time.Second)).Get(context.Background(), "t1", ResolvedBucket{}); err != nil {
		t.Fatal(err)
	}
	if gotSTS != STSSource(src) || got != (storeOptions{presignTTL: 9 * time.Minute, readIdle: 7 * time.Second}) {
		t.Fatalf("newStore got %v and %+v", gotSTS, got)
	}
}

// fakeSTSClient records the AssumeRole input it receives.
type fakeSTSClient struct{ inputs []*sts.AssumeRoleInput }

func (f *fakeSTSClient) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	f.inputs = append(f.inputs, in)
	exp := time.Now().Add(time.Hour)
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{
		AccessKeyId: aws.String("AKIAFAKE"), SecretAccessKey: aws.String("s"), SessionToken: aws.String("t"), Expiration: &exp,
	}}, nil
}

// The real store builder: a static bucket signs for its public endpoint, an
// assume-role bucket assumes the tenant's role through the injected STS
// client, and one with no STS source fails with a clear error.
func TestNewStore_BuildsEachAuthMode(t *testing.T) {
	ctx := context.Background()

	t.Run("static signs for the public endpoint", func(t *testing.T) {
		store, err := newStore(ctx, nil, storeOptions{presignTTL: time.Minute}, ResolvedBucket{Bucket: Bucket{
			Name: "b", Region: "us-east-1", AuthMode: AuthModeStatic, ForcePathStyle: true,
			Endpoint: "http://rustfs.internal:9000", PublicEndpoint: "https://storage.example.com", AccessKeyID: "k",
		}, SecretAccessKey: "s"})
		if err != nil {
			t.Fatal(err)
		}
		p, err := store.(storage.Presigner).PresignGet(ctx, "k", storage.PresignOptions{TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if p.Host != "storage.example.com" || !strings.HasPrefix(p.URL, "https://storage.example.com/b/k?") {
			t.Fatalf("presigned %s for host %q", p.URL, p.Host)
		}
	})

	t.Run("assume role uses the injected STS client for an hour-long session", func(t *testing.T) {
		fake := &fakeSTSClient{}
		store, err := newStore(ctx, StaticSTS{Client: fake}, storeOptions{presignTTL: time.Minute}, ResolvedBucket{Bucket: Bucket{
			Name: "b", Region: "us-east-1", AuthMode: AuthModeAssumeRole, PublicEndpoint: "https://s3.us-east-1.amazonaws.com",
			RoleARN: "arn:aws:iam::1:role/r", ExternalID: "kurra_ext_1",
		}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := store.(storage.Presigner).PresignGet(ctx, "k", storage.PresignOptions{TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if p.Host != "s3.us-east-1.amazonaws.com" {
			t.Fatalf("host = %q", p.Host)
		}
		if len(fake.inputs) != 1 {
			t.Fatalf("AssumeRole called %d times, want 1", len(fake.inputs))
		}
		in := fake.inputs[0]
		if aws.ToString(in.RoleArn) != "arn:aws:iam::1:role/r" || aws.ToString(in.ExternalId) != "kurra_ext_1" || aws.ToInt32(in.DurationSeconds) != 3600 {
			t.Fatalf("AssumeRole input = %+v", in)
		}
	})

	t.Run("assume role without an STS source says so", func(t *testing.T) {
		_, err := newStore(ctx, nil, storeOptions{presignTTL: time.Minute}, ResolvedBucket{Bucket: Bucket{Name: "b", AuthMode: AuthModeAssumeRole, ExternalID: "kurra_ext_1"}})
		if err == nil || !strings.Contains(err.Error(), "cannot assume AWS roles") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("assume role without an external id never calls STS", func(t *testing.T) {
		fake := &fakeSTSClient{}
		_, err := newStore(ctx, StaticSTS{Client: fake}, storeOptions{presignTTL: time.Minute}, ResolvedBucket{Bucket: Bucket{
			Name: "b", Region: "us-east-1", AuthMode: AuthModeAssumeRole, RoleARN: "arn:aws:iam::1:role/r",
		}})
		if !errors.Is(err, ErrNoExternalID) {
			t.Fatalf("err = %v, want ErrNoExternalID", err)
		}
		if len(fake.inputs) != 0 {
			t.Fatalf("AssumeRole called %d times, want 0", len(fake.inputs))
		}
	})
}
