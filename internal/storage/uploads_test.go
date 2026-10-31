package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// sweeperFake is a store with one open upload.
type sweeperFake struct {
	*fakeStore
	aborted []string
}

func (f *sweeperFake) ListIncompleteUploads(_ context.Context, prefix, _ string, _ time.Time) (UploadPage, error) {
	return UploadPage{Uploads: []IncompleteUpload{{Key: prefix + "k", UploadID: "u1"}}}, nil
}

func (f *sweeperFake) AbortUpload(_ context.Context, _, uploadID string) error {
	f.aborted = append(f.aborted, uploadID)
	return nil
}

// The wrapper reaches the sweeper under it, with a span for each call; with
// none under it, it has nothing open.
func TestNewInstrumentedStore_UploadSweeper(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	mp := metricnoop.NewMeterProvider()
	ctx := context.Background()

	f := &sweeperFake{fakeStore: newFakeStore()}
	s := NewInstrumentedStore(f, tp, mp)
	u, ok := UploadSweeperOf(s)
	if !ok {
		t.Fatal("the wrapper hides the store's sweeper")
	}
	page, err := u.ListIncompleteUploads(ctx, "reg/", "", time.Now())
	if err != nil || len(page.Uploads) != 1 {
		t.Fatalf("ListIncompleteUploads = %+v, %v", page, err)
	}
	if err := u.AbortUpload(ctx, "reg/k", "u1"); err != nil || len(f.aborted) != 1 {
		t.Fatalf("AbortUpload = %v, aborted %v", err, f.aborted)
	}
	if n := len(spans.Ended()); n != 2 {
		t.Fatalf("%d spans, want one per call", n)
	}

	plain := NewInstrumentedStore(newFakeStore(), tp, mp)
	u, ok = UploadSweeperOf(plain)
	if !ok {
		t.Fatal("the wrapper must always sweep, as it always copies")
	}
	if page, err := u.ListIncompleteUploads(ctx, "reg/", "", time.Now()); err != nil || len(page.Uploads) != 0 || page.NextCursor != "" {
		t.Fatalf("a store with no uploads listed %+v, %v", page, err)
	}
	if _, err := u.ListIncompleteUploads(ctx, "", "", time.Now()); !errors.Is(err, ErrEmptyPrefix) {
		t.Fatalf("empty prefix = %v, want ErrEmptyPrefix", err)
	}
	if err := u.AbortUpload(ctx, "reg/k", "u1"); err != nil {
		t.Fatal(err)
	}

	if _, ok := UploadSweeperOf(newFakeStore()); ok {
		t.Fatal("a store with no notion of an open upload has a sweeper")
	}
	if got, ok := UploadSweeperOf(struct{ Store }{f}); ok {
		t.Fatalf("an embedding that does not unwrap found %T", got)
	}
}
