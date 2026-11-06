package osvingest

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/osv"
)

// fakeEnqueuer records every job inserted — a narrow jobqueue.Enqueuer
// double, no real River client needed. duplicate makes each insert report
// being skipped as a duplicate.
type fakeEnqueuer struct {
	inserted  []string // "<kind> <ecosystem>"
	duplicate bool
}

func (e *fakeEnqueuer) Insert(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	switch a := args.(type) {
	case DeltaSyncArgs:
		e.inserted = append(e.inserted, "delta "+a.Ecosystem)
	case BootstrapArgs:
		e.inserted = append(e.inserted, "bootstrap "+a.Ecosystem)
	}
	return &rivertype.JobInsertResult{UniqueSkippedAsDuplicate: e.duplicate}, nil
}

func (e *fakeEnqueuer) sorted() []string {
	out := slices.Clone(e.inserted)
	slices.Sort(out)
	return out
}

var longAgo = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func bootstrapped() osv.SyncState {
	return osv.SyncState{Enabled: true, LastFullSyncAt: longAgo}
}

func TestDeltaSyncCoordinator_FansOutOnlyEnabled(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()
	if err := store.SetSyncState(ctx, "npm", bootstrapped()); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSyncState(ctx, "PyPI", bootstrapped()); err != nil {
		t.Fatal(err)
	}
	disabled := bootstrapped()
	disabled.Enabled = false
	if err := store.SetSyncState(ctx, "Go", disabled); err != nil {
		t.Fatal(err)
	}
	// Enabled and never imported, but its records are not on osv.dev.
	if err := store.SetSyncState(ctx, "Homebrew", osv.SyncState{Enabled: true, KurraEcosystem: "homebrew"}); err != nil {
		t.Fatal(err)
	}

	enqueuer := &fakeEnqueuer{}
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enqueuer}

	if err := worker.Work(ctx, &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if want := []string{"delta PyPI", "delta npm"}; !slices.Equal(enqueuer.sorted(), want) {
		t.Errorf("enqueued = %v, want %v (Go is disabled and Homebrew has its own feed; neither may be enqueued)", enqueuer.sorted(), want)
	}
}

func TestDeltaSyncCoordinator_NoEnabledEcosystems(t *testing.T) {
	store := newFakeStore()
	enqueuer := &fakeEnqueuer{}
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enqueuer}

	if err := worker.Work(context.Background(), &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(enqueuer.inserted) != 0 {
		t.Errorf("expected no jobs enqueued, got %v", enqueuer.inserted)
	}
}

// A tick fans out nothing for an ecosystem the sync has switched off.
func TestDeltaSyncCoordinator_DisabledEcosystemFansOutNothing(t *testing.T) {
	store := newFakeStore()
	disabled := bootstrapped()
	disabled.Enabled = false
	if err := store.SetSyncState(context.Background(), "npm", disabled); err != nil {
		t.Fatal(err)
	}
	enqueuer := &fakeEnqueuer{}
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enqueuer}
	if err := worker.Work(context.Background(), &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(enqueuer.inserted) != 0 {
		t.Errorf("enqueued %v, want nothing", enqueuer.inserted)
	}
}

// An enabled ecosystem with no full import gets a bootstrap, never a delta
// (which would only cancel itself), and the backoff after failures spaces the
// attempts out.
func TestDeltaSyncCoordinator_BootstrapsWithBackoffAndSkipsItsDelta(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true}                           // never attempted: due now
	store.syncStates["PyPI"] = osv.SyncState{Enabled: true, LastFullSyncAt: longAgo} // healthy
	store.syncStates["Go"] = osv.SyncState{Enabled: true, BootstrapAttemptedAt: t0, BootstrapFailures: 2}

	now := t0.Add(time.Minute)
	enq := &fakeEnqueuer{}
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enq, now: func() time.Time { return now }}
	run := func() []string {
		t.Helper()
		enq.inserted = nil
		if err := worker.Work(ctx, &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
			t.Fatalf("Work: %v", err)
		}
		return enq.sorted()
	}

	// Go failed twice a minute ago: its wait is 4h, so nothing is enqueued for it.
	if got, want := run(), []string{"bootstrap npm", "delta PyPI"}; !slices.Equal(got, want) {
		t.Errorf("tick 1 = %v, want %v", got, want)
	}
	now = t0.Add(4*time.Hour - time.Second)
	if got, want := run(), []string{"bootstrap npm", "delta PyPI"}; !slices.Equal(got, want) {
		t.Errorf("tick before the backoff elapses = %v, want %v", got, want)
	}
	now = t0.Add(4 * time.Hour)
	if got, want := run(), []string{"bootstrap Go", "bootstrap npm", "delta PyPI"}; !slices.Equal(got, want) {
		t.Errorf("tick after the backoff elapses = %v, want %v", got, want)
	}
}

func TestBootstrapBackoff(t *testing.T) {
	for failures, want := range map[int]time.Duration{
		-1: time.Hour, 0: time.Hour, 1: 2 * time.Hour, 2: 4 * time.Hour, 3: 8 * time.Hour,
		4: 16 * time.Hour, 5: 24 * time.Hour, 40: 24 * time.Hour,
	} {
		if got := bootstrapBackoff(failures); got != want {
			t.Errorf("bootstrapBackoff(%d) = %s, want %s", failures, got, want)
		}
	}
}

// A flagged-stale ecosystem is bootstrapped again and gets no delta meanwhile.
func TestDeltaSyncCoordinator_StaleFlaggedGetsBootstrapNotDelta(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, LastFullSyncAt: longAgo, BootstrapAttemptedAt: staleMarker}
	enq := &fakeEnqueuer{}
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enq}
	if err := worker.Work(context.Background(), &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if want := []string{"bootstrap npm"}; !slices.Equal(enq.inserted, want) {
		t.Errorf("enqueued = %v, want %v", enq.inserted, want)
	}
}

// An insert River drops as a duplicate is logged at debug, not treated as an
// error.
func TestDeltaSyncCoordinator_LogsSkippedDuplicate(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	store := newFakeStore()
	store.syncStates["npm"] = bootstrapped()
	worker := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: &fakeEnqueuer{duplicate: true}}
	if err := worker.Work(context.Background(), &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "level=DEBUG") || !strings.Contains(out, "insert skipped") || !strings.Contains(out, "npm") {
		t.Errorf("log = %q, want a debug line naming the skipped insert", out)
	}
}
