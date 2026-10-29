package bucket

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/storage"
)

// idleTrackingStore records whether its idle connections were closed.
type idleTrackingStore struct {
	countingFakeStore
	closed int
}

func (s *idleTrackingStore) CloseIdleConnections() { s.closed++ }

// A store replaced by a changed config has its idle connections closed; the
// store still in use does not.
func TestClientCache_ClosesIdleConnectionsOfAReplacedStore(t *testing.T) {
	var built []*idleTrackingStore
	restore := newStore
	newStore = func(context.Context, STSSource, storeOptions, ResolvedBucket) (storage.Store, error) {
		s := &idleTrackingStore{}
		built = append(built, s)
		return s, nil
	}
	defer func() { newStore = restore }()

	c := NewClientCache(nil, time.Minute)
	b := ResolvedBucket{Bucket: Bucket{TenantID: "t1", Name: "b", Region: "us-east-1", AuthMode: AuthModeStatic, AccessKeyID: "k1"}}
	ctx := context.Background()
	if _, err := c.Get(ctx, "t1", b); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "t1", b); err != nil {
		t.Fatal(err)
	}
	if built[0].closed != 0 {
		t.Fatal("an unchanged config must keep its store's connections")
	}
	b.AccessKeyID = "k2"
	if _, err := c.Get(ctx, "t1", b); err != nil {
		t.Fatal(err)
	}
	if len(built) != 2 || built[0].closed != 1 || built[1].closed != 0 {
		t.Fatalf("built %d, closed %d and %d; want the replaced store closed once", len(built), built[0].closed, built[len(built)-1].closed)
	}
}

// An instrumented cache hands out stores that keep every optional interface
// of the S3 store under them, and still closes the replaced one's
// connections.
func TestClientCache_WithInstrumentation(t *testing.T) {
	c := NewClientCache(nil, time.Minute, WithInstrumentation(tracenoop.NewTracerProvider(), noop.NewMeterProvider()))
	b := ResolvedBucket{Bucket: Bucket{
		TenantID: "t1", Name: "b", Region: "us-east-1", AuthMode: AuthModeStatic,
		Endpoint: "https://storage.example.com", PublicEndpoint: "https://storage.example.com", AccessKeyID: "k1",
	}, SecretAccessKey: "s"}
	got, err := c.Get(context.Background(), "t1", b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(storage.Unwrapper); !ok {
		t.Fatalf("store is a %T, want the instrumented wrapper", got)
	}
	for name, ok := range map[string]bool{
		"Presigner":   is[storage.Presigner](got),
		"Stater":      is[storage.Stater](got),
		"RangeGetter": is[storage.RangeGetter](got),
		"PrefixStore": is[storage.PrefixStore](got),
		"Copier":      is[storage.Copier](got),
	} {
		if !ok {
			t.Errorf("the instrumented store lost %s", name)
		}
	}
	if !is[storage.BucketChecker](got.(storage.Unwrapper).Unwrap()) {
		t.Error("the S3 store must stay reachable through Unwrap")
	}

	var closed []*idleTrackingStore
	restore := newStore
	newStore = func(context.Context, STSSource, storeOptions, ResolvedBucket) (storage.Store, error) {
		s := &idleTrackingStore{}
		closed = append(closed, s)
		return s, nil
	}
	defer func() { newStore = restore }()
	b.AccessKeyID = "k2"
	if _, err := c.Get(context.Background(), "t1", b); err != nil {
		t.Fatal(err)
	}
	b.AccessKeyID = "k3"
	if _, err := c.Get(context.Background(), "t1", b); err != nil {
		t.Fatal(err)
	}
	if closed[0].closed != 1 {
		t.Fatal("the store under a replaced wrapper must have its connections closed")
	}
}

// Without a public endpoint the S3 store does not presign, so the
// instrumented store has no Presigner and callers stream.
func TestClientCache_WithInstrumentation_NoPublicEndpoint(t *testing.T) {
	c := NewClientCache(nil, time.Minute, WithInstrumentation(tracenoop.NewTracerProvider(), noop.NewMeterProvider()))
	got, err := c.Get(context.Background(), "t1", ResolvedBucket{Bucket: Bucket{
		TenantID: "t1", Name: "b", Region: "us-east-1", AuthMode: AuthModeStatic,
		Endpoint: "https://storage.example.com", AccessKeyID: "k1",
	}, SecretAccessKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if is[storage.Presigner](got) {
		t.Fatal("the instrumented store presigns without a public endpoint")
	}
	if _, ok := storage.PresignerOf(got.(storage.Unwrapper).Unwrap()); ok {
		t.Fatal("PresignerOf accepted the S3 store without a public endpoint")
	}
}

func is[T any](v any) bool {
	_, ok := v.(T)
	return ok
}
