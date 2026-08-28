package ratelimit

import "sync"

// Concurrency is ConcurrencyLimiter's method set as an interface — see
// Limiter's doc comment (tokenbucket.go) for why this exists.
type Concurrency interface {
	TryAcquire(key string, max int) (ok bool, release func())
}

// ConcurrencyLimiter caps the number of simultaneously in-flight callers
// per key, created lazily on first use. Safe for concurrent use.
// Unweighted — every acquired slot counts as one; there's no per-request
// "cost" signal available anywhere in the codebase today (response size
// isn't known upfront for most ecosystems). A weighted TryAcquireN is a
// natural, additive extension if that changes.
type ConcurrencyLimiter struct {
	mu    sync.Mutex
	inUse map[string]int
}

var _ Concurrency = (*ConcurrencyLimiter)(nil)

// NewConcurrencyLimiter returns an empty ConcurrencyLimiter.
func NewConcurrencyLimiter() *ConcurrencyLimiter {
	return &ConcurrencyLimiter{inUse: make(map[string]int)}
}

// TryAcquire attempts to reserve one of key's max concurrent slots without
// blocking — there's no queuing primitive here, matching TokenBucket.Allow's
// reject-fast posture. max <= 0 disables the limit for key (always
// succeeds, no slot tracked). release is always non-nil and safe to call
// unconditionally, e.g. via an unconditional defer — a no-op when ok is
// false, when the limit was disabled, or if called more than once.
func (c *ConcurrencyLimiter) TryAcquire(key string, max int) (ok bool, release func()) {
	if max <= 0 {
		return true, func() {}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inUse[key] >= max {
		return false, func() {}
	}
	c.inUse[key]++

	var released bool
	release = func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if released {
			return
		}
		released = true
		c.inUse[key]--
		if c.inUse[key] <= 0 {
			delete(c.inUse, key)
		}
	}
	return true, release
}
