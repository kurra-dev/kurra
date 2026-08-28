package ratelimit

import (
	"context"
	"testing"
	"time"
)

func TestTokenBucket_BurstThenThrottles(t *testing.T) {
	// 10 tokens/sec, burst of 2: the first two calls should be immediate
	// (spending the initial full bucket), the third should block for
	// roughly 1/10s until a new token accrues.
	b := NewTokenBucket()
	ctx := context.Background()

	start := time.Now()
	if err := b.Wait(ctx, "upstream", 10, 2); err != nil {
		t.Fatalf("1st Wait: %v", err)
	}
	if err := b.Wait(ctx, "upstream", 10, 2); err != nil {
		t.Fatalf("2nd Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
		t.Fatalf("first two calls (within burst) took %v, want near-instant", elapsed)
	}

	if err := b.Wait(ctx, "upstream", 10, 2); err != nil {
		t.Fatalf("3rd Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Fatalf("3rd call (past burst) took only %v, want to have waited for a new token", elapsed)
	}
}

func TestTokenBucket_KeysAreIndependent(t *testing.T) {
	// A slow bucket for "tenant-a" must not affect a separate bucket for
	// "tenant-b" — each key gets its own budget.
	b := NewTokenBucket()
	ctx := context.Background()

	if err := b.Wait(ctx, "tenant-a", 1, 1); err != nil { // 1 token/sec, burst 1: a second call would block ~1s
		t.Fatalf("tenant-a Wait: %v", err)
	}

	start := time.Now()
	if err := b.Wait(ctx, "tenant-b", 1, 1); err != nil {
		t.Fatalf("tenant-b Wait: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("tenant-b (a fresh key) took %v, want near-instant despite tenant-a's bucket being spent", elapsed)
	}
}

func TestTokenBucket_ZeroRateDisabled(t *testing.T) {
	b := NewTokenBucket()
	ctx := context.Background()
	for range 100 {
		if err := b.Wait(ctx, "upstream", 0, 0); err != nil {
			t.Fatalf("Wait with rate limiting disabled: %v", err)
		}
	}
	if ok, _, _ := b.Allow("upstream", 0, 0); !ok {
		t.Fatal("Allow with rate limiting disabled: want true")
	}
}

func TestTokenBucket_ContextCancellation(t *testing.T) {
	b := NewTokenBucket()
	ctx := context.Background()
	if err := b.Wait(ctx, "upstream", 1, 1); err != nil { // burst spent by the first call; second would wait ~1s
		t.Fatalf("1st Wait: %v", err)
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := b.Wait(cancelCtx, "upstream", 1, 1); err == nil {
		t.Fatal("expected Wait to return an error once its context deadline passed")
	}
}

func TestTokenBucket_Allow_RejectsWhenEmptyWithRetryAfter(t *testing.T) {
	b := NewTokenBucket()
	if ok, _, _ := b.Allow("tenant", 1, 1); !ok {
		t.Fatal("1st Allow: want true (full burst)")
	}

	ok, retryAfter, _ := b.Allow("tenant", 1, 1)
	if ok {
		t.Fatal("2nd Allow: want false, bucket should be empty")
	}
	if retryAfter < time.Second || retryAfter > 2*time.Second {
		t.Fatalf("retryAfter = %v, want ~1s (ceiled, floored at 1s)", retryAfter)
	}
}

func TestTokenBucket_Allow_RemainingReflectsConsumption(t *testing.T) {
	b := NewTokenBucket()
	ok, _, remaining := b.Allow("tenant", 1, 5)
	if !ok {
		t.Fatal("Allow: want true")
	}
	if remaining != 4 {
		t.Fatalf("remaining = %d, want 4 (burst 5, one just consumed)", remaining)
	}
}

func TestTokenBucket_PerCallRateBurstCanChange(t *testing.T) {
	// A key's effective cap is whatever burst the current call passes, not
	// fixed at first use — resolveTenantLimits() may pass a different
	// burst per request as a tenant's settings change. Verify raising the
	// burst lets more tokens accumulate than the original, smaller cap
	// would have allowed; refill doesn't jump instantly, so this needs a
	// real (short) sleep between calls to accrue tokens under the new cap.
	const rate = 10000.0 // tokens/sec — fast enough that a few ms accrues many tokens

	small := NewTokenBucket()
	if ok, _, _ := small.Allow("tenant", rate, 1); !ok {
		t.Fatal("1st Allow (burst 1): want true")
	}
	time.Sleep(5 * time.Millisecond)
	if _, _, remaining := small.Allow("tenant", rate, 1); remaining != 0 {
		t.Fatalf("remaining = %d, want 0: a burst of 1 should clamp accrued tokens down before this call consumes one", remaining)
	}

	large := NewTokenBucket()
	if ok, _, _ := large.Allow("tenant", rate, 1); !ok {
		t.Fatal("1st Allow (burst 1): want true")
	}
	time.Sleep(5 * time.Millisecond)
	if _, _, remaining := large.Allow("tenant", rate, 50); remaining == 0 {
		t.Fatal("remaining = 0, want tokens accrued over 5ms at 10000/sec to exceed the old burst of 1 once the cap is raised to 50")
	}
}
