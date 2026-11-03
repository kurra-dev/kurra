package cache

import (
	"context"
	"log/slog"
	"time"

	"github.com/kurra-dev/kurra/internal/fairqueue"
)

// UpstreamPause is a throttle window one replica opened for a caller on an
// upstream host, as it tells the deployment's others.
type UpstreamPause struct {
	// Host is the host's canonical key (registry.HostKey), and Caller the
	// upstream credential it was called with, "" for the anonymous egress.
	Host, Caller string
	// Status is the throttling status that opened the window: 429 or 503.
	Status int
	Until  time.Time
	// Level is the window's place in the caller's escalation, 1 for the
	// first in a row; 0 when the sender didn't say.
	Level int
}

// PauseSharer carries throttle windows between the replicas of a deployment,
// so a caller an upstream throttles on one replica is held back on all of
// them, its queued calls refused at once. The others take the window's end
// and its level, without escalating on receipt, so the next throttle on any
// replica opens the next level. A distributed implementation is an
// enterprise capability; nil (the default) keeps each replica's windows its
// own.
type PauseSharer interface {
	// PublishPause tells the other replicas of p.
	PublishPause(ctx context.Context, p UpstreamPause) error
	// SubscribePauses calls apply with each pause another replica publishes
	// until ctx ends, returning nil, or the subscription fails.
	SubscribePauses(ctx context.Context, apply func(UpstreamPause)) error
}

const (
	// pausePublishTimeout bounds telling the other replicas of a window.
	pausePublishTimeout = 2 * time.Second
	// pauseResubscribeDelay is how long SharePauses waits to subscribe again
	// after a subscription fails.
	pauseResubscribeDelay = time.Second
)

// pauseOpened publishes a window this replica's host table opened, apart from
// the call whose outcome opened it.
func (g *Gateway) pauseOpened(p fairqueue.Pause) {
	sharer := g.Pauses
	if sharer == nil {
		return
	}
	g.goroutines.Go(g.stopCtx, "cache.pause_publish", func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, pausePublishTimeout)
		defer cancel()
		if err := sharer.PublishPause(ctx, UpstreamPause{Host: p.Host, Caller: p.Caller, Status: p.Status, Until: p.Until, Level: p.Level}); err != nil {
			slog.WarnContext(ctx, "upstream pause not shared with the other replicas", "host", hostLabel(p.Host), "err", err)
		}
	})
}

// applyPause takes a window another replica opened: until its end, at most
// maxBackoff from now, kept if this replica's own is longer, and its level,
// when higher than this replica's, without a step of its own. The caller's
// calls queued toward the host are refused at once, and checkBackoff refuses
// its next ones.
func (g *Gateway) applyPause(p UpstreamPause) {
	now := time.Now()
	until := p.Until
	if limit := now.Add(maxBackoff); until.After(limit) {
		until = limit
	}
	if p.Host == "" || !isThrottle(p.Status) || !until.After(now) {
		return
	}
	g.backoff.adopt(rateKey(p.Host, p.Caller), p.Status, until, now, p.Level)
	if c := g.inflightCaps; c.fair {
		c.hosts.SetPause(p.Host, p.Caller, p.Status, until, p.Level)
	}
}

// SharePauses applies the windows the deployment's other replicas open, from
// Pauses, subscribing again after a failure, until ctx ends. Without Pauses
// it returns at once.
func (g *Gateway) SharePauses(ctx context.Context) {
	if g.Pauses == nil {
		return
	}
	for ctx.Err() == nil {
		err := g.Pauses.SubscribePauses(ctx, g.applyPause)
		if ctx.Err() != nil {
			return
		}
		slog.WarnContext(ctx, "upstream pause subscription ended, subscribing again", "err", err)
		t := time.NewTimer(pauseResubscribeDelay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
