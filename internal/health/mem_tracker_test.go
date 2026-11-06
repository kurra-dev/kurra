package health

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestMemTracker_RecordSuccessThenStatus_CountsWithinWindow(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	ctx := context.Background()

	tr.RecordSuccess(ctx, "k")
	tr.RecordSuccess(ctx, "k")
	tr.RecordFailure(ctx, "k")

	summary, err := tr.Status(ctx, "k")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Successes != 2 || summary.Failures != 1 {
		t.Fatalf("summary = %+v, want {Successes:2 Failures:1}", summary)
	}
	if summary.Window != time.Hour {
		t.Fatalf("Window = %v, want 1h", summary.Window)
	}
}

func TestMemTracker_FailureReason(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	ctx := context.Background()
	tr.RecordFailure(ctx, "k")
	if s, _ := tr.Status(ctx, "k"); s.Reason != "" || s.Failures != 1 {
		t.Fatalf("a failure without a reason: %+v", s)
	}
	tr.RecordFailureReason(ctx, "k", "credential_rejected")
	tr.RecordSuccess(ctx, "k")
	s, _ := tr.Status(ctx, "k")
	if s.Reason != "credential_rejected" || s.Failures != 2 || s.Successes != 1 {
		t.Fatalf("summary = %+v", s)
	}
	if s, _ := tr.Status(ctx, "other"); s.Reason != "" {
		t.Errorf("another key has reason %q", s.Reason)
	}
	// A reason older than the window is dropped with its failure.
	tr.mu.Lock()
	tr.entries["k"].reasonAt = time.Now().Add(-2 * time.Hour)
	tr.mu.Unlock()
	if s, _ := tr.Status(ctx, "k"); s.Reason != "" {
		t.Errorf("a reason outside the window is still reported: %q", s.Reason)
	}
}

func TestMemTracker_UnknownKey_ReportsZero(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	summary, err := tr.Status(context.Background(), "never-seen")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Total() != 0 {
		t.Fatalf("Total = %d, want 0", summary.Total())
	}
}

// TestMemTracker_BucketsOutsideWindowDoNotCount rotates the ring's clock
// forward past the full window (by directly backdating lastRotated,
// since rotate keys off wall-clock delta rather than an injectable
// clock) and confirms a stale observation falls out of Status.
func TestMemTracker_BucketsOutsideWindowDoNotCount(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	ctx := context.Background()
	tr.RecordSuccess(ctx, "k")

	tr.mu.Lock()
	tr.entries["k"].lastRotated = time.Now().Add(-2 * time.Hour)
	tr.mu.Unlock()

	summary, err := tr.Status(ctx, "k")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Total() != 0 {
		t.Fatalf("Total = %d, want 0 after the window fully elapsed", summary.Total())
	}
}

// TestMemTracker_RingWrapsCorrectly backdates lastRotated by a handful of
// bucket-widths (fewer than a full window) and confirms rotate advances
// the cursor by exactly that many slots rather than wiping everything.
func TestMemTracker_RingWrapsCorrectly(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute) // 60 buckets
	ctx := context.Background()
	tr.RecordSuccess(ctx, "k")

	tr.mu.Lock()
	tr.entries["k"].lastRotated = time.Now().Add(-5 * time.Minute)
	tr.mu.Unlock()

	tr.RecordSuccess(ctx, "k") // triggers rotate: 5 ticks forward, old success falls out of a *different* slot but stays within the 60-bucket window

	summary, err := tr.Status(ctx, "k")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if summary.Successes != 2 {
		t.Fatalf("Successes = %d, want 2 (both still within the 1h window)", summary.Successes)
	}
}

func TestMemTracker_ConcurrentRecordAndStatus_NoRace(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	ctx := context.Background()

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 50 {
				tr.RecordSuccess(ctx, "shared")
				tr.RecordFailure(ctx, "shared")
				_, _ = tr.Status(ctx, "shared")
			}
		})
	}
	wg.Wait()
}

func TestMemTracker_SweepEvictsStaleKeys(t *testing.T) {
	tr := NewMemTracker(time.Hour, time.Minute)
	ctx := context.Background()
	tr.RecordSuccess(ctx, "stale")

	tr.mu.Lock()
	tr.entries["stale"].lastRotated = time.Now().Add(-3 * time.Hour)
	tr.lastSweptAt = time.Now().Add(-2 * time.Hour) // force the next record to trigger a sweep
	tr.mu.Unlock()

	tr.RecordSuccess(ctx, "fresh") // triggers sweepLocked as a side effect

	tr.mu.Lock()
	_, stillPresent := tr.entries["stale"]
	tr.mu.Unlock()
	if stillPresent {
		t.Fatal("stale key survived a sweep 2*window past its last activity")
	}
}
