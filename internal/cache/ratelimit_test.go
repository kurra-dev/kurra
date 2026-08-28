package cache

import (
	"context"
	"testing"
	"time"
)

func TestRateLimiter_BurstThenThrottles(t *testing.T) {
	// 10 tokens/sec, burst of 2: the first two calls should be immediate
	// (spending the initial full bucket), the third should block for
	// roughly 1/10s until a new token accrues.
	l := newRateLimiter(10, 2)
	ctx := context.Background()

	start := time.Now()
	if err := l.Wait(ctx, "upstream"); err != nil {
		t.Fatalf("1st Wait: %v", err)
	}
	if err := l.Wait(ctx, "upstream"); err != nil {
		t.Fatalf("2nd Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("first two calls (within burst) took %v, want near-instant", elapsed)
	}

	if err := l.Wait(ctx, "upstream"); err != nil {
		t.Fatalf("3rd Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Fatalf("3rd call (past burst) took only %v, want to have waited for a new token", elapsed)
	}
}

func TestRateLimiter_KeysAreIndependent(t *testing.T) {
	// A slow bucket for "npm" must not affect a separate bucket for
	// "pypi" — each upstream gets its own budget.
	l := newRateLimiter(1, 1) // 1 token/sec, burst 1: second call on the same key would block ~1s
	ctx := context.Background()

	if err := l.Wait(ctx, "npm"); err != nil {
		t.Fatalf("npm Wait: %v", err)
	}

	start := time.Now()
	if err := l.Wait(ctx, "pypi"); err != nil {
		t.Fatalf("pypi Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("pypi (a fresh key) took %v, want near-instant despite npm's bucket being spent", elapsed)
	}
}

func TestRateLimiter_ZeroRateDisabled(t *testing.T) {
	l := newRateLimiter(0, 0)
	ctx := context.Background()
	for range 100 {
		if err := l.Wait(ctx, "upstream"); err != nil {
			t.Fatalf("Wait with rate limiting disabled: %v", err)
		}
	}
}

func TestRateLimiter_ContextCancellation(t *testing.T) {
	l := newRateLimiter(1, 1) // burst spent by the first call; second would wait ~1s
	ctx := context.Background()
	if err := l.Wait(ctx, "upstream"); err != nil {
		t.Fatalf("1st Wait: %v", err)
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := l.Wait(cancelCtx, "upstream"); err == nil {
		t.Fatal("expected Wait to return an error once its context deadline passed")
	}
}
