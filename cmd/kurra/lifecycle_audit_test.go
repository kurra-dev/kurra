package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
)

type recordingStore struct {
	audit.Store
	events []audit.Event
	err    error
}

func (s *recordingStore) Record(_ context.Context, e audit.Event) error {
	s.events = append(s.events, e)
	return s.err
}

func TestRecordLifecycle(t *testing.T) {
	store := &recordingStore{}
	l := audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), store)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the stop event is written after the signal context is cancelled
	recordLifecycle(context.Background(), l, audit.ActionSystemStart, "v1")
	recordLifecycle(ctx, l, audit.ActionSystemStop, "v1")

	if len(store.events) != 2 {
		t.Fatalf("got %d events, want 2", len(store.events))
	}
	for i, want := range []string{audit.ActionSystemStart, audit.ActionSystemStop} {
		e := store.events[i]
		if e.Action != want || e.Actor != "system" || e.TenantID != "" || e.OrganizationID != "" {
			t.Errorf("event %d = %+v, want system-chain %s", i, e, want)
		}
	}
}

func TestRecordLifecycle_StoreErrorIsNotFatal(t *testing.T) {
	store := &recordingStore{err: errors.New("db down")}
	l := audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), store)
	recordLifecycle(context.Background(), l, audit.ActionSystemStart, "v1")
}
