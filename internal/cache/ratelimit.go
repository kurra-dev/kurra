package cache

import (
	"context"
	"sync"
	"time"
)

// defaultUpstreamRate and defaultUpstreamBurst are the token-bucket
// parameters applied per upstream when a Gateway isn't given explicit
// limits — see WithUpstreamRateLimit. Conservative enough that a single
// tenant's misbehaving client can't alone get cachegate IP-blocked by an
// upstream registry, loose enough not to be noticeable under normal load
// (request coalescing already collapses the worst case — many callers
// racing for the same cold artifact — to one upstream call; this limiter
// is for many *different* cold artifacts fetched in a burst).
const (
	defaultUpstreamRate  = 5.0
	defaultUpstreamBurst = 10.0
)

// rateLimiter is a token bucket per key, created lazily and kept for the
// process lifetime. One instance is shared by a Gateway across all
// upstreams; each upstream gets its own bucket (see
// Gateway.upstreamRateKey) so a slow or throttled registry doesn't starve
// requests to others.
type rateLimiter struct {
	rate  float64 // tokens added per second
	burst float64 // bucket capacity

	mu      sync.Mutex
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, buckets: make(map[string]*tokenBucket)}
}

func (l *rateLimiter) bucket(key string) *tokenBucket {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &tokenBucket{tokens: l.burst, last: time.Now()}
		l.buckets[key] = b
	}
	return b
}

// Wait blocks until a token for key is available, or ctx is done first.
func (l *rateLimiter) Wait(ctx context.Context, key string) error {
	if l.rate <= 0 {
		return nil // rate limiting disabled
	}
	b := l.bucket(key)

	for {
		b.mu.Lock()
		now := time.Now()
		b.tokens += now.Sub(b.last).Seconds() * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now

		if b.tokens >= 1 {
			b.tokens--
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
		b.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
