package ratelimit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// holdOnce gives key a measure of how long a slot is held: about d.
func holdOnce(s *Inflight, key string, d time.Duration) {
	r, _ := s.Acquire(context.Background(), key, 1)
	time.Sleep(d)
	r()
}

// queueUp holds key's one slot and puts n callers in its line, and returns
// the release of the slot and a wait for the callers.
func queueUp(t *testing.T, s *Inflight, key string, n, queue int) (func(), func()) {
	t.Helper()
	hold, err := s.AcquireQueued(context.Background(), key, 1, queue, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			r, err := s.AcquireQueued(context.Background(), key, 1, queue, 0)
			if err != nil {
				t.Error(err)
				return
			}
			r()
		})
	}
	for s.Waiting() != int64(n) {
		time.Sleep(time.Millisecond)
	}
	return hold, wg.Wait
}

// Past its bound the wait line refuses at once, estimating how long the
// callers ahead take from how long slots have been held.
func TestInflight_AFullQueueRefusesAtOnceWithItsDrain(t *testing.T) {
	s := NewInflight()
	holdOnce(s, "a", 20*time.Millisecond)
	hold, wait := queueUp(t, s, "a", 2, 2)

	start := time.Now()
	_, err := s.AcquireQueued(context.Background(), "a", 1, 2, 0)
	var full *QueueFullError
	if !errors.As(err, &full) || time.Since(start) > 10*time.Millisecond {
		t.Fatalf("err = %v after %s, want a QueueFullError at once", err, time.Since(start))
	}
	if full.Wait < 50*time.Millisecond {
		t.Fatalf("drain = %s, want about three holds of 20ms", full.Wait)
	}
	hold()
	wait()
	if s.Waiting() != 0 || s.InUse("a") != 0 {
		t.Fatalf("waiting %d, held %d after every caller left", s.Waiting(), s.InUse("a"))
	}
}

// Within its bound, the line refuses at once a caller that would wait longer
// than maxWait, and takes one that would not.
func TestInflight_ALineThatWouldTakeTooLongRefusesAtOnce(t *testing.T) {
	s := NewInflight()
	holdOnce(s, "a", 20*time.Millisecond)
	hold, wait := queueUp(t, s, "a", 3, 100)

	if _, err := s.AcquireQueued(context.Background(), "a", 1, 100, 30*time.Millisecond); !errors.As(err, new(*QueueFullError)) {
		t.Fatalf("err = %v, want a refusal: four holds of 20ms ahead is past 30ms", err)
	}
	got := make(chan error, 1)
	go func() {
		r, err := s.AcquireQueued(context.Background(), "a", 1, 100, time.Second)
		if err == nil {
			r()
		}
		got <- err
	}()
	for s.Waiting() != 4 {
		time.Sleep(time.Millisecond)
	}
	hold()
	wait()
	if err := <-got; err != nil {
		t.Fatalf("a caller that would wait well within the bound: %v", err)
	}
}

// Callers that leave the line while waiting are no longer counted.
func TestInflight_WaitingCountsOnlyThoseStillWaiting(t *testing.T) {
	s := NewInflight()
	hold, _ := s.Acquire(context.Background(), "a", 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.AcquireQueued(ctx, "a", 1, 4, 0)
		done <- err
	}()
	for s.Waiting() != 1 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if s.Waiting() != 0 {
		t.Fatalf("waiting = %d after the caller left", s.Waiting())
	}
	hold()
}
