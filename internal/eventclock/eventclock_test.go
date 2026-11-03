package eventclock_test

import (
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// within fails t unless fn returns before a few seconds of real time pass: a
// Fake that waits for a goroutine it should not would otherwise hang the test.
func within(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the clock never settled")
	}
}

func TestFake_FiresInTimeThenScheduleOrder(t *testing.T) {
	clk := eventclock.NewFake(start)
	var mu sync.Mutex
	var got []string
	at := map[string]time.Duration{}
	for _, e := range []struct {
		name string
		d    time.Duration
	}{{"c", 3 * time.Second}, {"a1", time.Second}, {"b", 2 * time.Second}, {"a2", time.Second}} {
		clk.AfterFunc(e.d, func() {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, e.name)
			at[e.name] = clk.Since(start)
		})
	}
	within(t, clk.Run)

	want := []string{"a1", "a2", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("fired %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fired %v, want %v", got, want)
		}
	}
	if at["a2"] != time.Second || at["c"] != 3*time.Second {
		t.Errorf("fired a2 at %s and c at %s, want 1s and 3s", at["a2"], at["c"])
	}
	if now := clk.Since(start); now != 3*time.Second {
		t.Errorf("clock at %s after Run, want 3s", now)
	}
}

func TestFake_StopAndReset(t *testing.T) {
	clk := eventclock.NewFake(start)
	var mu sync.Mutex
	fired := map[string]time.Duration{}
	record := func(name string) func() {
		return func() {
			mu.Lock()
			defer mu.Unlock()
			fired[name] = clk.Since(start)
		}
	}
	stopped := clk.AfterFunc(time.Second, record("stopped"))
	moved := clk.AfterFunc(time.Second, record("moved"))
	if !stopped.Stop() {
		t.Error("Stop of a pending timer reported it was not pending")
	}
	if stopped.Stop() {
		t.Error("a second Stop reported the timer pending")
	}
	if !moved.Reset(5 * time.Second) {
		t.Error("Reset of a pending timer reported it was not pending")
	}
	within(t, clk.Run)

	if _, ok := fired["stopped"]; ok {
		t.Error("a stopped timer fired")
	}
	if fired["moved"] != 5*time.Second {
		t.Errorf("reset timer fired at %s, want 5s", fired["moved"])
	}
	if moved.Reset(time.Second) {
		t.Error("Reset of a fired timer reported it pending")
	}
}

func TestFake_AdvanceStopsAtItsLimit(t *testing.T) {
	clk := eventclock.NewFake(start)
	var mu sync.Mutex
	var fired []time.Duration
	for _, d := range []time.Duration{time.Second, 10 * time.Second} {
		clk.AfterFunc(d, func() {
			mu.Lock()
			defer mu.Unlock()
			fired = append(fired, clk.Since(start))
		})
	}
	within(t, func() { clk.Advance(5 * time.Second) })
	mu.Lock()
	n := len(fired)
	mu.Unlock()
	if n != 1 || clk.Since(start) != 5*time.Second {
		t.Fatalf("after Advance(5s): %d fired, clock at %s; want 1 and 5s", n, clk.Since(start))
	}
	within(t, clk.Run)
	if len(fired) != 2 || fired[1] != 10*time.Second {
		t.Fatalf("after Run fired at %v, want [1s 10s]", fired)
	}
}

func TestFake_WaitsForCountedGoroutinesToBlock(t *testing.T) {
	clk := eventclock.NewFake(start)
	woke := make(chan struct{})
	clk.AfterFunc(time.Hour, func() {
		clk.Add(1) // for the goroutine it wakes
		close(woke)
	})
	var before, after time.Duration
	clk.Go(func() {
		// Real work the clock must not run ahead of.
		time.Sleep(20 * time.Millisecond)
		before = clk.Since(start)
		clk.Add(-1)
		<-woke
		after = clk.Since(start)
	})
	began := time.Now()
	within(t, clk.Run)

	if before != 0 {
		t.Errorf("the clock moved to %s while a counted goroutine was running", before)
	}
	if after != time.Hour {
		t.Errorf("woken at %s, want 1h", after)
	}
	if real := time.Since(began); real > 2*time.Second {
		t.Errorf("an hour of fake time took %s of real time", real)
	}
}

func TestFake_TimerChannel(t *testing.T) {
	clk := eventclock.NewFake(start)
	var first, second time.Time
	clk.Go(func() {
		timer := clk.NewTimer(time.Minute)
		clk.Add(-1)
		first = <-timer.C()
		timer.Reset(time.Minute)
		clk.Add(-1)
		second = <-timer.C()
	})
	within(t, clk.Run)

	if first.Sub(start) != time.Minute || second.Sub(start) != 2*time.Minute {
		t.Errorf("received %s and %s, want 1m and 2m", first.Sub(start), second.Sub(start))
	}
}

func TestFake_StopDiscardsAnUnreceivedTime(t *testing.T) {
	clk := eventclock.NewFake(start)
	timer := clk.NewTimer(time.Second)
	if !clk.Step() {
		t.Fatal("Step found no event")
	}
	// The fired time counts a goroutine to receive it; discarding it must
	// give that count back, or the clock waits for ever.
	if timer.Stop() {
		t.Error("Stop of a fired timer reported it pending")
	}
	within(t, clk.Settle)
	select {
	case <-timer.C():
		t.Error("a time was received after Stop")
	default:
	}
	if clk.Step() {
		t.Error("Step fired an event after the only one was stopped")
	}
}

func TestFake_ResetDiscardsAnUnreceivedTime(t *testing.T) {
	clk := eventclock.NewFake(start)
	timer := clk.NewTimer(time.Second)
	clk.Step()
	timer.Reset(time.Second)
	var got time.Time
	clk.Go(func() {
		clk.Add(-1)
		got = <-timer.C()
	})
	within(t, clk.Run)
	if got.Sub(start) != 2*time.Second {
		t.Errorf("received %s, want the reset timer's 2s", got.Sub(start))
	}
}

func TestFake_ManySleepers(t *testing.T) {
	clk := eventclock.NewFake(start)
	const n = 200
	woke := make([]time.Duration, n)
	for i := range n {
		clk.Go(func() {
			clk.Sleep(time.Duration(i) * time.Second)
			woke[i] = clk.Since(start)
			// A second wait, scheduled from a goroutine the clock just woke.
			clk.Sleep(time.Second)
		})
	}
	within(t, clk.Run)
	for i, d := range woke {
		if d != time.Duration(i)*time.Second {
			t.Fatalf("sleeper %d woke at %s, want %ds", i, d, i)
		}
	}
	if now := clk.Since(start); now != n*time.Second {
		t.Errorf("clock at %s after Run, want %ds", now, n)
	}
}

func TestFake_AddBelowZeroPanics(t *testing.T) {
	clk := eventclock.NewFake(start)
	defer func() {
		if recover() == nil {
			t.Error("Add(-1) on an empty count did not panic")
		}
	}()
	clk.Add(-1)
}

func TestReal(t *testing.T) {
	var clk eventclock.Clock = eventclock.Real{}
	before := clk.Now()
	fired := make(chan struct{})
	clk.AfterFunc(time.Millisecond, func() { close(fired) })
	timer := clk.NewTimer(time.Millisecond)
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Fatal("AfterFunc never fired")
	}
	select {
	case <-timer.C():
	case <-time.After(5 * time.Second):
		t.Fatal("timer never sent")
	}
	if clk.Since(before) <= 0 {
		t.Error("no time passed")
	}
	pending := clk.AfterFunc(time.Hour, func() { t.Error("a stopped timer fired") })
	if !pending.Stop() {
		t.Error("Stop of a pending timer reported it was not pending")
	}
	eventclock.Real{}.Add(-1) // counts nothing, so never panics
}
