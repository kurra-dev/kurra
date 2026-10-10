// Package ratelimit provides two independent, per-key limiting primitives
// — TokenBucket (requests/second with burst) and ConcurrencyLimiter (max
// simultaneous in-flight per key) — with no knowledge of HTTP, gin, or
// tenancy. Composition (which key to use, what to do on rejection) is the
// caller's job. See the architecture doc's rate-limiting design decision
// for why these stay two primitives rather than one merged type, and why
// there's no queuing, priority levels, or shuffle-sharding here.
//
// rate/burst/max are call-time arguments, not constructor fields: state
// persists per key, but the policy applied to it — fixed for every key
// (internal/cache's per-upstream limiter) or resolved fresh per call
// (internal/api's per-tenant limiter) — is the caller's to supply each time.
//
// Limiter and Concurrency are TokenBucket's and ConcurrencyLimiter's
// method sets as interfaces, so callers can be handed a distributed
// backend (an enterprise-only capability, see the architecture doc's
// "Extending kurra" section) instead of the in-memory implementations
// here without caring which they got — this package itself stays free of
// that backend's dependency either way.
package ratelimit

import (
	"context"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/shardmap"
)

// Limiter is TokenBucket's method set as an interface, so a caller
// (cache.upstreamLimiter, internal/api's tenantRateLimit) can be handed
// either the in-memory TokenBucket or a distributed, HA-shared backend
// (an enterprise-only capability — see the architecture doc's "Extending
// kurra" section) without knowing which it got.
type Limiter interface {
	Wait(ctx context.Context, key string, rate, burst float64) error
	Allow(key string, rate, burst float64) (ok bool, retryAfter time.Duration, remaining int)
}

// TokenBucket is a per-key token bucket, created lazily on first use and
// kept for the life of the TokenBucket. Safe for concurrent use.
type TokenBucket struct {
	buckets *shardmap.Map[*bucket]
}

var _ Limiter = (*TokenBucket)(nil)

type bucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

// NewTokenBucket returns an empty TokenBucket.
func NewTokenBucket() *TokenBucket {
	return &TokenBucket{buckets: shardmap.New[*bucket](shardmap.DefaultShards)}
}

// bucketFor returns key's bucket, creating one seeded to a full burst on
// first use. The map is sharded and the common case is a hit, so a request
// only ever waits on the other requests of its own shard.
func (b *TokenBucket) bucketFor(key string, burst float64) *bucket {
	if e, ok := b.buckets.Load(key); ok {
		return e
	}
	e, _ := b.buckets.LoadOrStore(key, &bucket{tokens: burst, last: time.Now()})
	return e
}

// refill accrues tokens since e.last and reclamps to burst — a call-time
// argument (see package doc), so a key's effective cap can change between
// calls. Must be called with e.mu held.
func refill(e *bucket, rate, burst float64) float64 {
	now := time.Now()
	e.tokens += now.Sub(e.last).Seconds() * rate
	if e.tokens > burst {
		e.tokens = burst
	}
	e.last = now
	return e.tokens
}

// Wait blocks until a token for key is available under rate/burst, or ctx
// is done first. rate <= 0 disables limiting (returns nil immediately).
// For a caller that wants to block rather than reject — see Allow for the
// non-blocking alternative.
func (b *TokenBucket) Wait(ctx context.Context, key string, rate, burst float64) error {
	if rate <= 0 {
		return nil
	}
	e := b.bucketFor(key, burst)

	for {
		e.mu.Lock()
		tokens := refill(e, rate, burst)
		if tokens >= 1 {
			e.tokens--
			e.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - tokens) / rate * float64(time.Second))
		e.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Allow reports whether a token for key is immediately available under
// rate/burst, consuming one if so — the non-blocking counterpart to Wait
// for a caller that must reject rather than queue (the inbound/gin path:
// queuing a request that's about to stream a large artifact would just
// hold a client connection open for no benefit). rate <= 0 disables
// limiting (always allowed). When ok is false, retryAfter is the time
// until a token will next be available, rounded up to a whole second — the
// unit the HTTP Retry-After header needs, and never less than one second
// so a caller never sends "Retry-After: 0". When ok is true, remaining is
// the bucket's token count after consuming one, floored to a non-negative
// int.
func (b *TokenBucket) Allow(key string, rate, burst float64) (ok bool, retryAfter time.Duration, remaining int) {
	if rate <= 0 {
		return true, 0, 0
	}
	e := b.bucketFor(key, burst)

	e.mu.Lock()
	defer e.mu.Unlock()
	tokens := refill(e, rate, burst)
	if tokens >= 1 {
		e.tokens--
		return true, 0, max(int(e.tokens), 0)
	}
	return false, ceilSeconds(time.Duration((1 - tokens) / rate * float64(time.Second))), 0
}

// ceilSeconds rounds d up to the next whole second, with a floor of one
// second.
func ceilSeconds(d time.Duration) time.Duration {
	secs := d / time.Second
	if d%time.Second != 0 {
		secs++
	}
	return max(secs, 1) * time.Second
}
