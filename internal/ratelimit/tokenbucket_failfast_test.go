package ratelimit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A wait whose turn is past the deadline is refused at once, with the wait it
// would have had.
func TestTokenBucket_WaitPastTheDeadlineIsRefusedAtOnce(t *testing.T) {
	tb := NewTokenBucket()
	if err := tb.Wait(context.Background(), "k", 1, 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := tb.Wait(ctx, "k", 1, 1)
	elapsed := time.Since(start)
	var tooLong *WaitTooLongError
	if !errors.As(err, &tooLong) {
		t.Fatalf("err = %v, want a WaitTooLongError", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("a WaitTooLongError must match context.DeadlineExceeded")
	}
	if elapsed > 20*time.Millisecond {
		t.Fatalf("refused after %v, want at once", elapsed)
	}
	if tooLong.Wait < 900*time.Millisecond || tooLong.Wait > time.Second {
		t.Fatalf("Wait = %v, want about one interval (1s)", tooLong.Wait)
	}
}

// A refused wait takes nothing: after any number of them, the next token comes
// when it would have without them.
func TestTokenBucket_ARefusedWaitTakesNoToken(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	tb := NewTokenBucket()
	tb.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	const rate, burst = 1, 2
	for range burst {
		if ok, _, _ := tb.Allow("k", rate, burst); !ok {
			t.Fatal("the burst")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for range 100 {
		if err := tb.Wait(ctx, "k", rate, burst); !errors.As(err, new(*WaitTooLongError)) {
			t.Fatalf("err = %v, want a WaitTooLongError", err)
		}
	}
	advance(time.Second)
	if ok, _, _ := tb.Allow("k", rate, burst); !ok {
		t.Fatal("no token one interval later: the refused waits took some")
	}
	if ok, _, _ := tb.Allow("k", rate, burst); ok {
		t.Fatal("two tokens one interval later")
	}
}

// Refund puts a token back, never past the burst, and does nothing for a key
// that has no bucket.
func TestTokenBucket_Refund(t *testing.T) {
	tb := NewTokenBucket()
	const rate, burst = 0.001, 2
	tb.Allow("k", rate, burst)
	tb.Allow("k", rate, burst)
	tb.Refund("k", rate, burst)
	tb.Refund("k", rate, burst)
	tb.Refund("k", rate, burst)
	for i := range burst {
		if ok, _, _ := tb.Allow("k", rate, burst); !ok {
			t.Fatalf("token %d of %d after the refunds", i+1, burst)
		}
	}
	if ok, _, _ := tb.Allow("k", rate, burst); ok {
		t.Fatal("a refund filled the bucket past its burst")
	}

	tb.Refund("never-seen", rate, burst)
	if tb.buckets.Len() != 1 {
		t.Fatal("a refund made a bucket for a key that had none")
	}
}

// Waiters with mixed deadlines, all at once: no more are admitted than the
// bucket allows over the run, and refused or abandoned ones return what they
// reserved, so the patient ones are admitted on schedule.
func TestTokenBucket_MixedDeadlinesConserveTokens(t *testing.T) {
	const rate, burst = 50.0, 5
	const patient, hasty = 40, 40
	const patience = 300 * time.Millisecond
	tb := NewTokenBucket()

	var admitted atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for i := range patient + hasty {
		wg.Go(func() {
			timeout := patience
			if i%2 == 1 {
				timeout = time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			if tb.Wait(ctx, "k", rate, burst) == nil {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)

	if most := burst + int64(rate*elapsed.Seconds()) + 1; admitted.Load() > most {
		t.Fatalf("%d admitted in %v, want at most %d (burst + rate x elapsed)", admitted.Load(), elapsed, most)
	}
	// Every slot up to the patient waiters' deadline is theirs to take.
	if least := burst + int64(rate*patience.Seconds()) - 2; admitted.Load() < least {
		t.Fatalf("%d admitted, want at least %d: tokens were lost to refused waiters", admitted.Load(), least)
	}
}
