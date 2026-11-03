package ratelimit

import "sync"

// Concurrency is ConcurrencyLimiter's method set as an interface — see
// Limiter's doc comment (tokenbucket.go) for why this exists.
type Concurrency interface {
	TryAcquire(key string, max int) (ok bool, release func())
	// InUse is how many of key's slots are held here.
	InUse(key string) int
	// Limit is the cap a TryAcquire of limit holds a key to here; limit <= 0
	// is no cap.
	Limit(limit int) int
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
	if c.inUse[key] >= max {
		c.mu.Unlock()
		return false, func() {}
	}
	c.inUse[key]++
	c.mu.Unlock()

	// Made after the lock, so the key's other callers do not wait on it.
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

// InUse is how many of key's slots are held.
func (c *ConcurrencyLimiter) InUse(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inUse[key]
}

// Limit is limit: a key is held to the max TryAcquire is given.
func (c *ConcurrencyLimiter) Limit(limit int) int { return limit }
