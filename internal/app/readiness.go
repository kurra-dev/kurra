package app

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// readinessPingTimeout bounds one database ping.
	readinessPingTimeout = time.Second
	// readinessCacheTTL is how long a ping result is reused, so a burst of
	// probes costs one ping rather than one per probe.
	readinessCacheTTL = 2 * time.Second
)

// pinger is the part of *bun.DB (promoted from its *sql.DB) readiness needs.
type pinger interface {
	PingContext(ctx context.Context) error
}

// readiness reports whether this process should receive traffic: it is not
// draining and the database answers a ping. Object storage, Valkey and the
// job queue are deliberately not checked; they have degraded modes, and
// gating on a dependency every replica shares would turn a partial outage
// into a fleet-wide unready state.
type readiness struct {
	db      pinger
	timeout time.Duration
	ttl     time.Duration
	now     func() time.Time

	draining atomic.Bool

	// mu is held across the ping, so concurrent callers share one in-flight
	// ping and then read its cached result.
	mu sync.Mutex
	at time.Time // when the cached result was taken; zero before the first ping
	ok bool
}

func newReadiness(db pinger) *readiness {
	return &readiness{db: db, timeout: readinessPingTimeout, ttl: readinessCacheTTL, now: time.Now}
}

// beginDrain makes every later Ready call report false. It is one-way: a
// draining process never becomes ready again.
func (r *readiness) beginDrain() { r.draining.Store(true) }

// Ready reports whether the process should receive traffic. It is safe for
// concurrent use.
func (r *readiness) Ready(ctx context.Context) bool {
	if r.draining.Load() {
		return false
	}
	ok := r.databaseUp(ctx)
	// A caller that waited on the lock may hold a result taken before the
	// drain began.
	return ok && !r.draining.Load()
}

func (r *readiness) databaseUp(ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && r.now().Sub(r.at) < r.ttl {
		return r.ok
	}
	// Detached from the caller's cancellation: a probe that gives up early
	// must not cache a failure for the callers behind it.
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
	defer cancel()
	err := r.db.PingContext(pctx)
	ok := err == nil
	switch {
	case !ok && (r.at.IsZero() || r.ok):
		slog.Warn("readiness: database ping failed, reporting unavailable", "err", err)
	case ok && !r.at.IsZero() && !r.ok:
		slog.Info("readiness: database ping recovered")
	}
	r.ok, r.at = ok, r.now()
	return ok
}
