package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultUpstreamMaxWait is how long a request queues for the per-upstream rate
// limit before it is told to come back later.
const defaultUpstreamMaxWait = 30 * time.Second

// ErrUpstreamBusy is returned when the rate limit toward an upstream would keep
// a request waiting longer than the bound. kurra is the one holding back, not
// the upstream.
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

// waitUpstreamBounded is WaitUpstream, giving up with ErrUpstreamBusy once the
// wait passes the bound. Without it a burst of different cold artifacts queues
// every request behind the limit, each holding a goroutine, an upload slot and
// a client that has usually gone by the time its turn comes.
func (g *Gateway) waitUpstreamBounded(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	limit := g.upstreamMaxWait
	if limit == 0 {
		limit = defaultUpstreamMaxWait
	}
	if limit < 0 {
		return g.WaitUpstream(ctx, principal, art, adapter)
	}
	waitCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := g.WaitUpstream(waitCtx, principal, art, adapter)
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return &ErrUpstreamBusy{Artifact: art, RetryAfter: limit}
	}
	return err
}
