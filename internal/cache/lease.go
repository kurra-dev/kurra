package cache

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// FetchLeaser lets replicas of one deployment agree on who fetches a cold
// artifact. Coalescing inside a process keeps its requests to one fetch, but N
// replicas that all miss would otherwise make N upstream fetches and N writes
// to one key. A distributed implementation is an enterprise capability; nil
// (the default) leaves each replica to coalesce on its own.
type FetchLeaser interface {
	// Acquire takes the lease on key for ttl. ok is false when another holder
	// has it. An error means the lease store cannot say.
	Acquire(ctx context.Context, key string, ttl time.Duration) (lease FetchLease, ok bool, err error)
}

// FetchLease is a held lease.
type FetchLease interface {
	// Extend pushes the lease's expiry out to ttl from now. It reports false
	// when the lease is no longer held.
	Extend(ctx context.Context, ttl time.Duration) bool
	// Release gives the lease up. Releasing a lease that expired is harmless.
	Release(ctx context.Context)
}

const (
	defaultLeaseTTL     = 60 * time.Second
	defaultLeasePoll    = 250 * time.Millisecond
	defaultLeaseMaxWait = 5 * time.Minute
)

// populateShared is populate under the deployment-wide lease: the replica that
// takes it fetches, the others wait for the object to appear. Every failure of
// the lease itself falls back to fetching, because a lease store that is down
// must cost some duplicate fetches, not the ability to serve.
func (g *Gateway) populateShared(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	if g.Leaser == nil {
		return g.populate(ctx, store, key, principal, art, adapter)
	}
	ttl, poll, maxWait := durationOr(g.leaseTTL, defaultLeaseTTL), durationOr(g.leasePoll, defaultLeasePoll), durationOr(g.leaseMaxWait, defaultLeaseMaxWait)
	deadline := time.Now().Add(maxWait)

	for first := true; ; first = false {
		// The holder may have finished while this waited.
		if !first {
			if exists, err := store.Exists(ctx, key); err == nil && exists {
				return nil
			}
		}
		lease, ok, err := g.Leaser.Acquire(ctx, key, ttl)
		if err != nil {
			slog.WarnContext(ctx, "fetch lease unavailable, fetching without it", "ecosystem", art.Ecosystem, "err", err)
			return g.populate(ctx, store, key, principal, art, adapter)
		}
		if ok {
			return g.populateHolding(ctx, lease, ttl, store, key, principal, art, adapter)
		}
		if time.Now().After(deadline) {
			slog.WarnContext(ctx, "another replica held the fetch lease too long, fetching anyway", "ecosystem", art.Ecosystem)
			return g.populate(ctx, store, key, principal, art, adapter)
		}
		time.Sleep(poll/2 + rand.N(poll)) //nolint:gosec // jitter, not security
	}
}

// populateHolding runs populate while keeping lease alive.
func (g *Gateway) populateHolding(ctx context.Context, lease FetchLease, ttl time.Duration, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	stop := make(chan struct{})
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		t := time.NewTicker(max(ttl/3, time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				lease.Extend(ctx, ttl)
			}
		}
	}()
	defer func() {
		close(stop)
		<-renewed
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		lease.Release(releaseCtx)
	}()
	return g.populate(ctx, store, key, principal, art, adapter)
}

func durationOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
