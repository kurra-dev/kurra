package storage_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// plainStore hides every optional interface of the store it wraps.
type plainStore struct{ storage.Store }

// copyRefuser reports every copy as unsupported.
type copyRefuser struct{ *memstore.Store }

func (copyRefuser) Copy(context.Context, string, string) error { return storage.ErrCopyUnsupported }

func promoteFixture(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Put(ctx, "reg/.pending/a/pkg-1.0.0.tgz", bytes.NewBufferString("payload")); err != nil {
		t.Fatal(err)
	}
	if err := storage.Promote(ctx, s, "reg/.pending/a/pkg-1.0.0.tgz", "reg/pkg-1.0.0.tgz"); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	rc, err := s.Get(ctx, "reg/pkg-1.0.0.tgz")
	if err != nil {
		t.Fatalf("the promoted object is missing: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if b, _ := io.ReadAll(rc); string(b) != "payload" {
		t.Fatalf("promoted content = %q", b)
	}
	if ok, _ := s.Exists(ctx, "reg/.pending/a/pkg-1.0.0.tgz"); ok {
		t.Fatal("the staged object was not removed")
	}
}

func TestPromote_UsesTheStoresCopy(t *testing.T) { promoteFixture(t, memstore.New()) }

func TestPromote_CopiesByReadingWhenTheStoreCannot(t *testing.T) {
	promoteFixture(t, plainStore{memstore.New()})
}

func TestPromote_CopiesByReadingWhenTheCopyIsUnsupported(t *testing.T) {
	promoteFixture(t, copyRefuser{memstore.New()})
}

func TestPromote_FindsACopierBehindAWrapper(t *testing.T) {
	inner := memstore.New()
	wrapped := storage.NewInstrumentedStore(plainStoreWithCopy{inner}, tracenoop.NewTracerProvider(), noop.NewMeterProvider())
	promoteFixture(t, wrapped)
	if inner.Len() != 1 {
		t.Fatalf("store holds %d objects, want 1", inner.Len())
	}
}

// plainStoreWithCopy is a store the instrumented wrapper does not forward
// Copy for, since Copier is not one of the interfaces it composes.
type plainStoreWithCopy struct{ *memstore.Store }

func TestPromote_MissingSourceIsAnError(t *testing.T) {
	err := storage.Promote(context.Background(), memstore.New(), "reg/.pending/none", "reg/x")
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
