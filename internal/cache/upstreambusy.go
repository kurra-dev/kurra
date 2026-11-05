package cache

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"time"

	"github.com/kurra-dev/kurra/internal/fairqueue"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultUpstreamMaxWait is how long a request queues for the per-upstream rate
// limit before it is told to come back later.
const defaultUpstreamMaxWait = 30 * time.Second

// ErrUpstreamBusy is returned when the rate limit toward an upstream would keep
// a request waiting longer than the bound or its own deadline, or no in-flight
// slot freed within the queue wait. kurra is the one holding back, not the
// upstream.
type ErrUpstreamBusy struct {
	Artifact registry.Artifact
	// RetryAfter is how long the client should leave before asking again:
	// the base delay, not yet spread for the clients refused together.
	RetryAfter time.Duration
	// Reason is why the call was refused, as cache.refused counts it.
	Reason string
}

func (e *ErrUpstreamBusy) Error() string {
	return fmt.Sprintf("cache: too many requests queued for the upstream of %s, retry in %s", e.Artifact.CacheKey(), e.RetryAfter.Round(time.Second))
}

// WithUpstreamMaxWait sets how long a request waits for the per-upstream rate
// limit. Zero uses defaultUpstreamMaxWait; negative waits as long as the
// request's context allows.
func WithUpstreamMaxWait(d time.Duration) Option {
	return func(g *Gateway) { g.upstreamMaxWait = d }
}

// upstreamWaitBound is how long a call may wait for rate-limit tokens, before
// its slot and again once it holds one; negative is as long as its context
// allows.
func (g *Gateway) upstreamWaitBound() time.Duration {
	if g.upstreamMaxWait == 0 {
		return defaultUpstreamMaxWait
	}
	return g.upstreamMaxWait
}

// waitUpstreamBounded runs wait, a wait for rate-limit tokens for art, for at
// most limit (none when negative), answering ErrUpstreamBusy at once when the
// limiter's next turn comes after limit or ctx's deadline, with RetryAfter set
// to that turn. Without it a burst of different cold artifacts queues every
// request behind the limit, each holding a goroutine, an upload slot and a
// client that has usually gone by the time its turn comes.
func (g *Gateway) waitUpstreamBounded(ctx context.Context, tenantID string, art registry.Artifact, limit time.Duration, wait func(context.Context) error) error {
	waitCtx := ctx
	if limit > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	err := wait(waitCtx)
	var tooLong *ratelimit.WaitTooLongError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooLong):
		g.countRefusal(ctx, tenantID, art.Ecosystem, RefusedRateLimit)
		return &ErrUpstreamBusy{Artifact: art, RetryAfter: tooLong.Wait, Reason: RefusedRateLimit}
	case limit > 0 && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		// A backend that slept until the bound rather than refusing up front.
		g.countRefusal(ctx, tenantID, art.Ecosystem, RefusedRateLimit)
		return &ErrUpstreamBusy{Artifact: art, RetryAfter: g.upstreamWaitBound(), Reason: RefusedRateLimit}
	}
	return fmt.Errorf("cache: rate limit: %w", err)
}

// Reasons of an ErrUpstreamBusy a response treats apart: the rate limit
// would hold the call too long, and the upstream host's breaker is open.
// Every other reason is a queue's.
const (
	RefusedRateLimit   = "upstream_rate_limit"
	RefusedUnavailable = string(fairqueue.ReasonUpstreamUnavailable)
)

// RefusedQuotaShare is cache.refused's reason for a tenant refused because it
// has used its fair share of an anonymous upstream quota others are owed.
const RefusedQuotaShare = "quota_share"

// maxRetryAfter bounds a Retry-After drawn from an estimate.
const maxRetryAfter = time.Minute

// retryAfterFor is the base Retry-After for a request refused while the work
// ahead of it is expected to take wait, at most a minute (fallback when there
// is no estimate). The response spreads it (JitteredRetryAfter), once.
func retryAfterFor(wait, fallback time.Duration) time.Duration {
	if wait <= 0 {
		wait = fallback
	}
	return min(wait, maxRetryAfter)
}

// JitteredRetryAfter is a Retry-After of d to one and a half times d, in
// whole seconds of at least one, so the clients refused together come back
// spread out, none before d.
func JitteredRetryAfter(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	return ceilSecond(d + rand.N(d/2+1)) //nolint:gosec // jitter, not security
}

// ceilSecond rounds d up to a whole second, at least one: the unit of a
// Retry-After header.
func ceilSecond(d time.Duration) time.Duration {
	if r := d % time.Second; r != 0 {
		d += time.Second - r
	}
	return max(d, time.Second)
}
