package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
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
	// RetryAfter is how long the client should leave before asking again.
	RetryAfter time.Duration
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

// waitUpstreamBounded waits for a token of kind (and of own, the budget of
// the credential the call goes out with), answering ErrUpstreamBusy at
// once when the limiter's next turn comes after the bound or ctx's deadline,
// with RetryAfter set to that turn. Without it a burst of different cold
// artifacts queues every request behind the limit, each holding a goroutine,
// an upload slot and a client that has usually gone by the time its turn
// comes.
func (g *Gateway) waitUpstreamBounded(ctx context.Context, kind UpstreamKind, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, own credentialBudget) error {
	limit := g.upstreamMaxWait
	if limit == 0 {
		limit = defaultUpstreamMaxWait
	}
	waitCtx := ctx
	if limit > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	err := g.waitUpstreamFor(waitCtx, kind, principal, art, adapter, own)
	var tooLong *ratelimit.WaitTooLongError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooLong):
		return &ErrUpstreamBusy{Artifact: art, RetryAfter: ceilSecond(tooLong.Wait)}
	case limit > 0 && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		// A backend that slept until the bound rather than refusing up front.
		return &ErrUpstreamBusy{Artifact: art, RetryAfter: limit}
	}
	return err
}

// ceilSecond rounds d up to a whole second, at least one: the unit of a
// Retry-After header.
func ceilSecond(d time.Duration) time.Duration {
	if r := d % time.Second; r != 0 {
		d += time.Second - r
	}
	return max(d, time.Second)
}
