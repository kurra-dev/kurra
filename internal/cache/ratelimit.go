package cache

import (
	"context"

	"github.com/therealgambo/cachegate/internal/ratelimit"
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

// upstreamLimiter adapts internal/ratelimit.TokenBucket's per-call
// rate/burst API to Gateway's needs: every upstream shares one fixed
// policy (only bucket state differs per key), so this just closes over
// that policy and always passes it through.
type upstreamLimiter struct {
	tb          *ratelimit.TokenBucket
	rate, burst float64
}

func newUpstreamLimiter(rate, burst float64) *upstreamLimiter {
	return &upstreamLimiter{tb: ratelimit.NewTokenBucket(), rate: rate, burst: burst}
}

// Wait blocks until a token for key is available, or ctx is done first.
func (l *upstreamLimiter) Wait(ctx context.Context, key string) error {
	return l.tb.Wait(ctx, key, l.rate, l.burst)
}
