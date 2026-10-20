package audit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type ctxKey struct{}

// fakeStore fails a write whose context is done, like the database does.
type fakeStore struct {
	Store
	events []Event
	seen   any
	block  bool
}

func (s *fakeStore) Record(ctx context.Context, e Event) error {
	if s.block {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.seen = ctx.Value(ctxKey{})
	s.events = append(s.events, e)
	return nil
}

func newTestLogger(store Store) (*Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return NewLogger(slog.New(slog.NewTextHandler(&buf, nil)), store), &buf
}

func TestLogger_RecordSurvivesCancelledContext(t *testing.T) {
	store := &fakeStore{}
	l, _ := newTestLogger(store)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := l.Record(ctx, Event{Actor: "u1", Action: "x"}); err != nil {
		t.Fatalf("Record on a cancelled context: %v", err)
	}
	if len(store.events) != 1 {
		t.Fatalf("stored %d events, want 1", len(store.events))
	}
}

func TestLogger_RecordSurvivesExpiredDeadline(t *testing.T) {
	store := &fakeStore{}
	l, _ := newTestLogger(store)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	if err := l.Record(ctx, Event{Action: "x"}); err != nil {
		t.Fatalf("Record on an expired context: %v", err)
	}
	if len(store.events) != 1 {
		t.Fatalf("stored %d events, want 1", len(store.events))
	}
}

func TestLogger_RecordKeepsContextValues(t *testing.T) {
	store := &fakeStore{}
	l, _ := newTestLogger(store)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "v"))
	cancel()

	if err := l.Record(ctx, Event{Action: "x"}); err != nil {
		t.Fatal(err)
	}
	if store.seen != "v" {
		t.Errorf("store saw context value %v, want v", store.seen)
	}
}

func TestLogger_RecordBoundsTheWrite(t *testing.T) {
	store := &fakeStore{block: true}
	var buf bytes.Buffer
	l := &Logger{slog: slog.New(slog.NewTextHandler(&buf, nil)), store: store, timeout: 50 * time.Millisecond}

	start := time.Now()
	err := l.Record(context.Background(), Event{Actor: "u1", Action: "x"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("write was not bounded: took %s", time.Since(start))
	}
	out := buf.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, `"audit write failed"`) {
		t.Errorf("no error-level failure line in log output:\n%s", out)
	}
}

func TestLogger_RecordNilStore(t *testing.T) {
	l, buf := newTestLogger(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := l.Record(ctx, Event{Action: "x"}); err != nil {
		t.Fatalf("Record with no store: %v", err)
	}
	if !strings.Contains(buf.String(), "action=x") {
		t.Errorf("event not logged to stdout:\n%s", buf.String())
	}
}

func TestDetach_Idempotent(t *testing.T) {
	ctx, cancel := Detach(context.Background())
	defer cancel()
	first, ok := ctx.Deadline()
	if !ok {
		t.Fatal("detached context has no deadline")
	}
	time.Sleep(5 * time.Millisecond)

	again, cancel2 := Detach(ctx)
	defer cancel2()
	second, _ := again.Deadline()
	if !second.Equal(first) {
		t.Errorf("second Detach moved the deadline from %v to %v", first, second)
	}
}

func TestDetach_DropsCancellationKeepsValues(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "v"))
	ctx, cancel := Detach(parent)
	defer cancel()
	cancelParent()

	if ctx.Err() != nil {
		t.Errorf("detached context followed the parent's cancellation: %v", ctx.Err())
	}
	if ctx.Value(ctxKey{}) != "v" {
		t.Error("detached context lost the parent's values")
	}
}
