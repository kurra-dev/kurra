package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// fakeStore is a minimal in-memory Store, for asserting the instrumented
// decorator passes calls (and their results) through unchanged.
type fakeStore struct {
	data map[string]string
}

func newFakeStore() *fakeStore { return &fakeStore{data: map[string]string{}} }

func (s *fakeStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	s.data[key] = string(b)
	return int64(len(b)), nil
}

func (s *fakeStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	v, ok := s.data[key]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewBufferString(v)), nil
}

func (s *fakeStore) Exists(ctx context.Context, key string) (bool, error) {
	_, ok := s.data[key]
	return ok, nil
}

func (s *fakeStore) Delete(ctx context.Context, key string) error {
	delete(s.data, key)
	return nil
}

// fakePresignStore additionally implements Presigner.
type fakePresignStore struct {
	*fakeStore
}

func (s *fakePresignStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "https://example.com/get/" + key, nil
}

func (s *fakePresignStore) PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error) {
	return "https://example.com/put/" + key, nil
}

func noopProviders() (tracenoop.TracerProvider, noop.MeterProvider) {
	return tracenoop.NewTracerProvider(), noop.NewMeterProvider()
}

func TestNewInstrumentedStore_PassThrough(t *testing.T) {
	tp, mp := noopProviders()
	next := newFakeStore()
	store := NewInstrumentedStore(next, tp, mp)

	ctx := context.Background()
	if _, err := store.Put(ctx, "k1", bytes.NewBufferString("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	exists, err := store.Exists(ctx, "k1")
	if err != nil || !exists {
		t.Fatalf("Exists: got (%v, %v), want (true, nil)", exists, err)
	}

	rc, err := store.Get(ctx, "k1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "hello" {
		t.Fatalf("Get body = %q, want %q", body, "hello")
	}

	if err := store.Delete(ctx, "k1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	exists, err = store.Exists(ctx, "k1")
	if err != nil || exists {
		t.Fatalf("Exists after Delete: got (%v, %v), want (false, nil)", exists, err)
	}

	// Errors pass through unchanged too.
	if _, err := store.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(missing) err = %v, want ErrNotFound", err)
	}
}

func TestNewInstrumentedStore_PresignerPassthrough(t *testing.T) {
	tp, mp := noopProviders()

	// A Store that doesn't implement Presigner must not come back as one.
	plain := NewInstrumentedStore(newFakeStore(), tp, mp)
	if _, ok := plain.(Presigner); ok {
		t.Fatal("expected the decorator over a non-Presigner Store to not implement Presigner")
	}

	// A Store that does implement Presigner must keep doing so through the
	// decorator — see cache.Gateway.PresignGet/PresignPut and
	// internal/api/oci.go, which feature-detect it via type assertion.
	presigning := NewInstrumentedStore(&fakePresignStore{fakeStore: newFakeStore()}, tp, mp)
	presigner, ok := presigning.(Presigner)
	if !ok {
		t.Fatal("expected the decorator over a Presigner Store to also implement Presigner")
	}

	url, err := presigner.PresignGet(context.Background(), "k1", time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if url != "https://example.com/get/k1" {
		t.Fatalf("PresignGet url = %q", url)
	}

	url, err = presigner.PresignPut(context.Background(), "k1", time.Minute, "deadbeef")
	if err != nil {
		t.Fatalf("PresignPut: %v", err)
	}
	if url != "https://example.com/put/k1" {
		t.Fatalf("PresignPut url = %q", url)
	}

	// The Store half of the interface still works on the Presigner variant.
	if _, err := presigning.Put(context.Background(), "k2", bytes.NewBufferString("x")); err != nil {
		t.Fatalf("Put on presigning variant: %v", err)
	}
}

// statFake adds Stater to any fake Store.
type statFake struct{ Store }

func (s statFake) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	if ok, _ := s.Exists(ctx, key); !ok {
		return ObjectInfo{}, ErrNotFound
	}
	return ObjectInfo{Size: 1, ETag: `"e"`}, nil
}

type presignStatFake struct{ *fakePresignStore }

func (s presignStatFake) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	return statFake{s.fakePresignStore}.Stat(ctx, key)
}

func TestNewInstrumentedStore_StaterPassthrough(t *testing.T) {
	tp, mp := noopProviders()
	ctx := context.Background()

	if _, ok := NewInstrumentedStore(newFakeStore(), tp, mp).(Stater); ok {
		t.Fatal("decorator over a non-Stater Store must not implement Stater")
	}

	tests := []struct {
		name        string
		next        Store
		wantPresign bool
	}{
		{"stater", statFake{newFakeStore()}, false},
		{"presigner and stater", presignStatFake{&fakePresignStore{fakeStore: newFakeStore()}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := NewInstrumentedStore(tt.next, tp, mp)
			stater, ok := store.(Stater)
			if !ok {
				t.Fatal("decorator over a Stater Store must implement Stater")
			}
			if _, ok := store.(Presigner); ok != tt.wantPresign {
				t.Fatalf("Presigner = %v, want %v", ok, tt.wantPresign)
			}
			if _, err := stater.Stat(ctx, "missing"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Stat(missing) err = %v, want ErrNotFound", err)
			}
			if _, err := store.Put(ctx, "k", bytes.NewBufferString("x")); err != nil {
				t.Fatalf("Put: %v", err)
			}
			if info, err := stater.Stat(ctx, "k"); err != nil || info.ETag != `"e"` {
				t.Fatalf("Stat = %+v, %v", info, err)
			}
		})
	}
}
