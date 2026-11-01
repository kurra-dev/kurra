package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// When room frees, a fill already running that needs more takes it ahead of
// a new fill waiting to be admitted.
func TestSpoolBudget_ARunningFillWaitsAheadOfANewOne(t *testing.T) {
	b := newSpoolBudget(100)
	if !b.reserve(95) {
		t.Fatal("setup")
	}
	var wg sync.WaitGroup
	var running, admitted bool
	wg.Go(func() { running = b.reserveWait(context.Background(), 10, time.Second, nil) })
	waitUntil(t, "the running fill waits", func() bool { return b.running.Load() == 1 })
	wg.Go(func() { admitted = b.admit(context.Background(), 10, 200*time.Millisecond, nil) })
	waitUntil(t, "the new fill waits", func() bool { return b.admitting.Load() == 1 })
	b.release(10)
	wg.Wait()
	if !running || admitted {
		t.Fatalf("running got room %v, new fill admitted %v; want only the running fill", running, admitted)
	}
	if got := b.inUse(); got != 95 {
		t.Fatalf("in use = %d, want 95", got)
	}
}

// A new fill is admitted only under the admission limit, and one that could
// never fit there is refused without waiting.
func TestSpoolBudget_AdmissionLeavesRoomForRunningFills(t *testing.T) {
	b := newSpoolBudget(100)
	if !b.admit(context.Background(), 90, 0, nil) {
		t.Fatal("90 of 100 not admitted")
	}
	if b.admit(context.Background(), 1, 0, nil) {
		t.Fatal("admitted past the admission limit")
	}
	if !b.reserve(10) {
		t.Fatal("a running fill could not use the last tenth")
	}
	b.release(100)
	start := time.Now()
	if b.admit(context.Background(), 91, time.Minute, nil) {
		t.Fatal("admitted more than could ever fit")
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("waited %s for what could never fit", waited)
	}
}

// A wait for room ends with its context, and leaves nothing taken.
func TestSpoolBudget_AWaitEndsWithItsContext(t *testing.T) {
	b := newSpoolBudget(10)
	b.reserve(10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- b.reserveWait(ctx, 5, time.Minute, nil) }()
	waitUntil(t, "the fill waits", func() bool { return b.running.Load() == 1 })
	cancel()
	if <-done {
		t.Fatal("took room after its context ended")
	}
	if b.inUse() != 10 || b.running.Load() != 0 {
		t.Fatalf("in use %d, waiting %d", b.inUse(), b.running.Load())
	}
}

// Many fills waiting and releasing never take more than the budget, and every
// wait ends with room or its bound.
func TestSpoolBudget_WaitsNeverExceedTheBudget(t *testing.T) {
	const limit = 1000
	b := newSpoolBudget(limit)
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			for range 50 {
				ok := false
				share := b.shareOf(fmt.Sprintf("t%d", i%3))
				if i%2 == 0 {
					ok = b.admit(context.Background(), 60, 50*time.Millisecond, share)
				} else {
					ok = b.reserveWait(context.Background(), 60, 50*time.Millisecond, share)
				}
				if used := b.inUse(); used > limit {
					t.Errorf("in use = %d, over the %d budget", used, limit)
				}
				if ok {
					b.releaseAs(60, share)
				}
			}
		})
	}
	wg.Wait()
	if b.inUse() != 0 || b.running.Load() != 0 || b.admitting.Load() != 0 {
		t.Fatalf("in use %d, waiting %d+%d after every fill ended", b.inUse(), b.running.Load(), b.admitting.Load())
	}
}

// A new fill that finds the spool full waits for room rather than being
// refused, and is refused at once when waiting is off.
func TestFill_ANewFillWaitsForRoomOnTheSpool(t *testing.T) {
	for _, tc := range []struct {
		name string
		wait time.Duration
		want error
	}{
		{"waits", 0, nil},
		{"does not wait", -1, ErrSpoolFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, group, dir := fillGateway(t, newCommitStore(), WithSpoolBudget(3<<20), WithSpoolWait(tc.wait))
			gw.directSlots = newTenantSlots(0)
			first := &pausingAdapter{body: bytes.Repeat([]byte("a"), 2<<20), pauseAt: 3 << 19, paused: make(chan struct{}), release: make(chan struct{})}
			second := &sizedAdapter{body: bytes.Repeat([]byte("b"), 1<<20)}
			art2 := fillArtifact
			art2.Name, art2.Path = "second", "second-1.0.0.tgz"

			noGoroutineLeak(t, group, func() {
				one := deliverAsync(context.Background(), gw, fillArtifact, first, DeliverOptions{})
				receiveClosed(t, "the first fill holds most of the spool", first.paused)
				two := deliverAsync(context.Background(), gw, art2, second, DeliverOptions{})
				if tc.want == nil {
					waitUntil(t, "the second fill waits to be admitted", func() bool { return gw.spoolBudget.admitting.Load() == 1 })
				}
				close(first.release)
				if r := receive(t, "the first request", one); r.err != nil {
					t.Fatal(r.err)
				}
				r := receive(t, "the second request", two)
				if !errors.Is(r.err, tc.want) || (tc.want == nil && !bytes.Equal(r.body, second.body)) {
					t.Fatalf("second: %d bytes, err %v; want err %v", len(r.body), r.err, tc.want)
				}
			})
			spoolLeft(t, gw, dir)
		})
	}
}
