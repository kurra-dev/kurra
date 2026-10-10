// Package ratelimit provides two independent, per-key limiting primitives
// — TokenBucket (requests/second with burst) and ConcurrencyLimiter (max
// simultaneous in-flight per key) — with no knowledge of HTTP, gin, or
// tenancy. Composition (which key to use, what to do on rejection) is the
// caller's job. See the architecture doc's rate-limiting design decision
// for why these stay two primitives rather than one merged type, and why
// there's no priority levels or shuffle-sharding here.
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
	"sync/atomic"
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

const (
	// idleBucketTTL is how long a bucket must go unused, and be back at a full
	// burst, before it is forgotten. A bucket that is full is the same as one
	// never made, so forgetting it changes nothing a caller can see.
	idleBucketTTL = 10 * time.Minute
	// bucketSweepInterval is how often idle buckets are looked for.
	bucketSweepInterval = time.Minute
)

// TokenBucket is a per-key token bucket, created lazily on first use and
// forgotten once it has been idle and full for idleBucketTTL. Safe for
// concurrent use.
//
// The buckets are held in a sharded map: the limiter sits on every request, so
// one lock over all keys would serialize them.
type TokenBucket struct {
	buckets   *shardmap.Map[*bucket]
	nextSweep atomic.Int64 // unix nanoseconds
	// now is the clock; nil means time.Now. A field so tests can move time.
	now func() time.Time
}

var _ Limiter = (*TokenBucket)(nil)

type bucket struct {
	mu     sync.Mutex
	tokens float64 // negative while reservations are queued ahead of the refill
	last   time.Time
	// rate and burst are those of the latest call, kept so a sweep can tell
	// whether the bucket has refilled.
	rate, burst float64
}

// NewTokenBucket returns an empty TokenBucket.
func NewTokenBucket() *TokenBucket {
	return &TokenBucket{buckets: shardmap.New[*bucket](shardmap.DefaultShards)}
}

func (b *TokenBucket) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// bucketFor returns key's bucket, creating one seeded to a full burst on
// first use. The common case is a hit on a sharded map, so a request only
// waits on the other requests of its own shard. Creating a bucket is also when
// idle ones are looked for, so nothing has to run in the background.
func (b *TokenBucket) bucketFor(key string, burst float64) *bucket {
	if e, ok := b.buckets.Load(key); ok {
		return e
	}
	now := b.clock()
	e, loaded := b.buckets.LoadOrStore(key, &bucket{tokens: burst, last: now, burst: burst})
	if !loaded {
		b.sweepIfDue(now)
	}
	return e
}

// sweepIfDue starts a sweep, off the caller's path, at most once an interval.
func (b *TokenBucket) sweepIfDue(now time.Time) {
	next := b.nextSweep.Load()
	if now.UnixNano() < next || !b.nextSweep.CompareAndSwap(next, now.Add(bucketSweepInterval).UnixNano()) {
		return
	}
	go b.sweep(now)
}

// sweep forgets buckets idle for idleBucketTTL that are back at a full burst. A
// bucket still owing tokens to queued waiters is kept, however long ago it was
// last called: forgetting the debt would let the key go over its rate.
func (b *TokenBucket) sweep(now time.Time) {
	b.buckets.DeleteFunc(func(_ string, e *bucket) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		idle := now.Sub(e.last)
		return idle > idleBucketTTL && e.tokens+idle.Seconds()*e.rate >= e.burst
	})
}

// refill accrues tokens since e.last and reclamps to burst — a call-time
// argument (see package doc), so a key's effective cap can change between
// calls. Must be called with e.mu held.
func refill(e *bucket, rate, burst float64, now time.Time) float64 {
	e.tokens += now.Sub(e.last).Seconds() * rate
	if e.tokens > burst {
		e.tokens = burst
	}
	e.last = now
	e.rate, e.burst = rate, burst
	return e.tokens
}

// Wait blocks until a token for key is available under rate/burst, or ctx
// is done first. rate <= 0 disables limiting (returns nil immediately).
// For a caller that wants to block rather than reject — see Allow for the
// non-blocking alternative.
//
// A waiter reserves its token at once, taking the next free slot even if that
// is in the future, and sleeps until the slot arrives. Waiters therefore leave
// in the order they came, one interval apart, each woken once: there is no
// loop of waiters waking together to race for the next token. A waiter that
// gives up returns its slot.
func (b *TokenBucket) Wait(ctx context.Context, key string, rate, burst float64) error {
	if rate <= 0 {
		return nil
	}
	e := b.bucketFor(key, burst)

	e.mu.Lock()
	e.tokens = refill(e, rate, burst, b.clock()) - 1
	var wait time.Duration
	if e.tokens < 0 {
		wait = time.Duration(-e.tokens / rate * float64(time.Second))
	}
	e.mu.Unlock()
	if wait <= 0 {
		return nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		e.mu.Lock()
		e.tokens = min(e.tokens+1, burst)
		e.mu.Unlock()
		return ctx.Err()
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
// int. Tokens reserved by waiting callers are not available.
func (b *TokenBucket) Allow(key string, rate, burst float64) (ok bool, retryAfter time.Duration, remaining int) {
	if rate <= 0 {
		return true, 0, 0
	}
	e := b.bucketFor(key, burst)

	e.mu.Lock()
	defer e.mu.Unlock()
	tokens := refill(e, rate, burst, b.clock())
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
