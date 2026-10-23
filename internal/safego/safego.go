// Package safego runs goroutines that must neither take the process down nor
// vanish unnoticed. A Group recovers a panic in the work it starts, logs it
// with the stack, counts it, and lets a shutdown wait for the work to finish.
//
// Use it for detached work whose failure nobody else would see: a goroutine
// started on behalf of a request that outlives it, or a long-lived loop. Work
// that already has its own stop-and-wait protocol does not need it.
package safego

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Restart timing for Supervise: the pause before the first restart, its
// ceiling, and how long a run must last before the pause starts over.
const (
	initialBackoff = time.Second
	maxBackoff     = 30 * time.Second
	stableRun      = time.Minute
)

// PanicCounter returns the counter NewGroup records panics on, created on mp.
// Its only attribute is the goroutine's name, which must stay a small fixed
// set of constants.
func PanicCounter(mp metric.MeterProvider) (metric.Int64Counter, error) {
	return mp.Meter("kurra/safego").Int64Counter("goroutine.panics",
		metric.WithDescription("Panics recovered in goroutines run through safego, by goroutine name"))
}

// Group runs goroutines and counts the ones still running. The zero value is
// not usable; use NewGroup.
//
// It keeps its own counter rather than a sync.WaitGroup: Go may be called
// while Wait is blocked and the count is zero, which WaitGroup forbids.
type Group struct {
	log    *slog.Logger
	panics metric.Int64Counter

	// Restart timing, fields so tests can shorten them.
	backoffMin, backoffMax, stableAfter time.Duration
	// sleep waits d or until ctx is done and reports whether d elapsed.
	sleep func(ctx context.Context, d time.Duration) bool

	mu      sync.Mutex
	next    uint64
	running map[uint64]string // id -> name of each goroutine still running
	idle    chan struct{}     // closed when running empties; nil while it is empty
}

// NewGroup returns a Group that logs on log (slog.Default when nil) and counts
// panics on panics (not counted when nil).
func NewGroup(log *slog.Logger, panics metric.Int64Counter) *Group {
	if log == nil {
		log = slog.Default()
	}
	return &Group{
		log:         log,
		panics:      panics,
		backoffMin:  initialBackoff,
		backoffMax:  maxBackoff,
		stableAfter: stableRun,
		sleep:       sleep,
		running:     make(map[uint64]string),
	}
}

// Go runs fn on a new goroutine with ctx, untouched: a caller that must
// outlive its request detaches ctx itself. A panic in fn is recovered, logged
// at Error with its stack, counted under name, and not re-raised. Go never
// refuses work, even while Wait is running.
func (g *Group) Go(ctx context.Context, name string, fn func(context.Context)) {
	id := g.add(name)
	go func() {
		defer g.done(id)
		defer func() {
			if v := recover(); v != nil {
				g.report(ctx, name, v)
			}
		}()
		fn(ctx)
	}()
}

// Wait blocks until no goroutine started by Go is running, and returns nil.
// If ctx ends first it logs the names of the goroutines still running and
// returns ctx.Err(). Goroutines started while Wait is blocked are waited for.
func (g *Group) Wait(ctx context.Context) error {
	g.mu.Lock()
	if len(g.running) == 0 {
		g.mu.Unlock()
		return nil
	}
	idle := g.idle
	g.mu.Unlock()

	select {
	case <-idle:
		return nil
	case <-ctx.Done():
	}
	g.mu.Lock()
	names := g.names()
	g.mu.Unlock()
	if len(names) == 0 { // finished as the deadline passed
		return nil
	}
	g.log.Error("goroutines still running at the shutdown deadline", "count", len(names), "names", names, "err", ctx.Err())
	return ctx.Err()
}

// Supervise runs fn until ctx ends, restarting it with exponential backoff
// (1s doubling to 30s, starting over after a run of a minute) after a panic. It
// blocks, so callers start it with go. It returns when fn returns normally,
// which is "done" and not a failure to restart, or when ctx is done. It catches
// panics on fn's own goroutine only: one on a goroutine fn itself starts is not
// caught. The loop is not counted by Wait, since it ends with ctx, not before
// it. Panics are logged and counted like Go's.
func (g *Group) Supervise(ctx context.Context, name string, fn func(context.Context)) {
	backoff := g.backoffMin
	for ctx.Err() == nil {
		started := time.Now()
		if g.runOnce(ctx, name, fn) {
			return
		}
		if time.Since(started) >= g.stableAfter {
			backoff = g.backoffMin
		}
		g.log.Warn("restarting goroutine after a panic", "name", name, "after", backoff)
		if !g.sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, g.backoffMax)
	}
}

// runOnce calls fn and reports whether it returned rather than panicked.
func (g *Group) runOnce(ctx context.Context, name string, fn func(context.Context)) (returned bool) {
	defer func() {
		if v := recover(); v != nil {
			g.report(ctx, name, v)
			returned = false
		}
	}()
	fn(ctx)
	return true
}

// report logs and counts a recovered panic. It runs inside the deferred
// function that recovered it, so the stack still shows where it was raised.
func (g *Group) report(ctx context.Context, name string, v any) {
	g.log.ErrorContext(ctx, "goroutine panicked", "name", name, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	if g.panics != nil {
		g.panics.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(attribute.String("name", name)))
	}
}

func (g *Group) add(name string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	if len(g.running) == 0 {
		g.idle = make(chan struct{})
	}
	g.running[g.next] = name
	return g.next
}

func (g *Group) done(id uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.running, id)
	if len(g.running) == 0 {
		close(g.idle)
		g.idle = nil
	}
}

// names lists the running goroutines' names, sorted, with a repeat per
// goroutine. g.mu must be held.
func (g *Group) names() []string {
	out := make([]string, 0, len(g.running))
	for _, n := range g.running {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
