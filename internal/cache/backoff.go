package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	// defaultBackoff is the first window when the upstream throttles
	// without a usable Retry-After; it doubles per consecutive throttle.
	defaultBackoff = 5 * time.Second
	// maxBackoff bounds any window, so a hostile or misconfigured
	// Retry-After can't park an upstream for hours.
	maxBackoff = 5 * time.Minute
	// backoffJitter is the fraction added on top of a window (never
	// subtracted, so Retry-After is always honoured) to spread retries.
	backoffJitter = 0.2
)

// ErrUpstreamBackoff is returned instead of contacting an upstream that
// recently answered 429/503: kurra is honouring its Retry-After.
type ErrUpstreamBackoff struct {
	Artifact registry.Artifact
	// StatusCode is the throttling status the upstream answered (429 or 503).
	StatusCode int
	RetryAfter time.Duration
}

func (e *ErrUpstreamBackoff) Error() string {
	return fmt.Sprintf("cache: upstream backing off for %s: status %d, retry in %s", e.Artifact.CacheKey(), e.StatusCode, e.RetryAfter.Round(time.Second))
}

// upstreamBackoff tracks, per tenant+upstream, the window during which
// the upstream asked not to be called again.
type upstreamBackoff struct {
	mu        sync.Mutex
	m         map[string]*backoffState
	lastSweep time.Time
}

type backoffState struct {
	until  time.Time
	status int
	fails  int
}

func newUpstreamBackoff() *upstreamBackoff {
	return &upstreamBackoff{m: make(map[string]*backoffState)}
}

// isThrottle reports whether status asks the caller to back off.
func isThrottle(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
}

// backoffWindow returns how long to stay away after the fails-th
// consecutive throttle: retryAfter when given, else defaultBackoff
// doubled per prior failure; capped at maxBackoff, then jittered upward.
func backoffWindow(retryAfter time.Duration, fails int) time.Duration {
	d := retryAfter
	if d <= 0 {
		d = defaultBackoff << min(max(fails-1, 0), 6)
	}
	d = min(d, maxBackoff)
	return d + time.Duration(rand.Float64()*backoffJitter*float64(d)) //nolint:gosec // jitter, not security
}

// note records a throttling response for key and returns the time left in
// its window. The schedule escalates once per window: a throttle while one is
// open, such as the rest of a burst of concurrent calls, only extends it to a
// longer Retry-After.
func (b *upstreamBackoff) note(key string, status int, retryAfter time.Duration, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.m[key]
	if !ok {
		st = &backoffState{}
		b.m[key] = st
	}
	if now.Before(st.until) {
		if until := now.Add(min(retryAfter, maxBackoff)); retryAfter > 0 && until.After(st.until) {
			st.until, st.status = until, status
		}
		return st.until.Sub(now)
	}
	st.fails++
	st.status = status
	w := backoffWindow(retryAfter, st.fails)
	st.until = now.Add(w)
	if now.Sub(b.lastSweep) >= backoffSweepInterval {
		b.sweepLocked(now)
		b.lastSweep = now
	}
	return w
}

// adopt opens key's window until until, as another replica opened it: kept
// if a longer one is open. The schedule takes the window's level when it is
// higher, without a step of its own; a level of 0 leaves it as it is.
func (b *upstreamBackoff) adopt(key string, status int, until, now time.Time, level int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.m[key]
	if !ok {
		st = &backoffState{}
		b.m[key] = st
	}
	st.fails = max(st.fails, level)
	if until.After(st.until) {
		st.until, st.status = until, status
	}
	if now.Sub(b.lastSweep) >= backoffSweepInterval {
		b.sweepLocked(now)
		b.lastSweep = now
	}
}

// backoffSweepInterval is how often closed windows are looked for.
const backoffSweepInterval = time.Minute

// sweep forgets windows that closed long enough ago that the next throttle
// would start the escalation over anyway.
func (b *upstreamBackoff) sweep(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
}

func (b *upstreamBackoff) sweepLocked(now time.Time) {
	for key, st := range b.m {
		if now.After(st.until.Add(maxBackoff)) {
			delete(b.m, key)
		}
	}
}

// remaining reports the time left in key's window and the status that
// opened it; ok is false when key may be contacted.
func (b *upstreamBackoff) remaining(key string, now time.Time) (left time.Duration, status int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, found := b.m[key]
	if !found || !now.Before(st.until) {
		return 0, 0, false
	}
	return st.until.Sub(now), st.status, true
}

// clear forgets key after a successful fetch.
func (b *upstreamBackoff) clear(key string) {
	b.mu.Lock()
	delete(b.m, key)
	b.mu.Unlock()
}

// A window is keyed by what the upstream throttles, which is the caller it
// sees: the credential when the request carries one, and otherwise the shared
// egress, which every tenant's anonymous requests come from. Keying by tenant
// would make each tenant find the throttle with a 429 of its own, so the
// upstream is hit once per tenant before the gateway has stopped.

// checkBackoff returns ErrUpstreamBackoff while art's upstream is inside a
// throttle window for the caller the upstream sees, counting the refusal for
// tenantID.
func (g *Gateway) checkBackoff(tenantID string, art registry.Artifact, adapter registry.Adapter) error {
	left, status, ok := g.backoff.remaining(g.upstreamRateKey(art, adapter), time.Now())
	if !ok {
		return nil
	}
	g.recordBackoff(tenantID, art, status, "rejected")
	return &ErrUpstreamBackoff{Artifact: art, StatusCode: status, RetryAfter: left}
}

// recordBackoff counts a backoff event of tenantID's call (labels: tenant,
// ecosystem, status, event).
func (g *Gateway) recordBackoff(tenantID string, art registry.Artifact, status int, event string) {
	g.backoffEvents.Add(context.Background(), 1, metric.WithAttributes(
		tenantAttr(tenantID),
		attribute.String("ecosystem", art.Ecosystem),
		attribute.Int("status", status),
		attribute.String("event", event),
	))
}

// observeUpstream opens or clears the backoff window from a fetch result.
func (g *Gateway) observeUpstream(tenantID string, art registry.Artifact, adapter registry.Adapter, err error) {
	key := g.upstreamRateKey(art, adapter)
	if err == nil {
		g.backoff.clear(key)
		return
	}
	var st *registry.ErrUpstreamStatus
	if errors.As(err, &st) && isThrottle(st.StatusCode) {
		w := g.backoff.note(key, st.StatusCode, st.RetryAfter, time.Now())
		g.recordBackoff(tenantID, art, st.StatusCode, "opened")
		slog.Warn("upstream throttled, backing off",
			"ecosystem", art.Ecosystem, "tenant_id", tenantID, "upstream_id", art.UpstreamID,
			"status_code", st.StatusCode, "retry_after", st.RetryAfter, "window", w)
	}
}
