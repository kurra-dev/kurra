package cache

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// defaultUpstreamRate and defaultUpstreamBurst are the token-bucket
// parameters applied per upstream when a Gateway isn't given explicit
// limits — see WithUpstreamRateLimit. Conservative enough that a single
// tenant's misbehaving client can't alone get kurra IP-blocked by an
// upstream registry, loose enough not to be noticeable under normal load
// (request coalescing already collapses the worst case — many callers
// racing for the same cold artifact — to one upstream call; this limiter
// is for many *different* cold artifacts fetched in a burst).
const (
	defaultUpstreamRate  = 5.0
	defaultUpstreamBurst = 10.0
)

// upstreamLimiter adapts a ratelimit.Limiter's per-call rate/burst API to
// Gateway's needs: every upstream shares one fixed policy (only bucket
// state differs per key), so this just closes over that policy and always
// passes it through. backend defaults to an in-memory ratelimit.TokenBucket
// (newUpstreamLimiter); WithUpstreamLimiterBackend swaps in a distributed
// one so every HA replica shares the same upstream budget instead of each
// enforcing its own — a distributed backend is an enterprise-only
// capability, see the architecture doc's "Extending kurra" section.
type upstreamLimiter struct {
	backend     ratelimit.Limiter
	rate, burst float64
}

func newUpstreamLimiter(rate, burst float64) *upstreamLimiter {
	return newUpstreamLimiterWithBackend(ratelimit.NewTokenBucket(), rate, burst)
}

func newUpstreamLimiterWithBackend(backend ratelimit.Limiter, rate, burst float64) *upstreamLimiter {
	return &upstreamLimiter{backend: backend, rate: rate, burst: burst}
}

// Wait blocks until a token for key is available, or ctx is done first.
func (l *upstreamLimiter) Wait(ctx context.Context, key string) error {
	return l.backend.Wait(ctx, key, l.rate, l.burst)
}
