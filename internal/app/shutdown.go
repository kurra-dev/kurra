package app

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
)

// The shutdown budget (shutdownBudget) is split into windows that overlap on
// purpose: the listeners keep accepting for the accept grace and then drain
// while running jobs finish, and the last flushReserve is kept for the steps
// that write what the drain produced (refusals, access counts) and for
// closing the pools.
const (
	// flushReserve is the part of the budget kept after the listeners and the
	// jobs have had their turn.
	flushReserve = 5 * time.Second
	// stopMargin is how long before the deadline the job client's Stop gives
	// up. River cancels job contexts when its soft-stop window ends, which is
	// earlier, and Stop then waits this long for them to return.
	stopMargin = 3 * time.Second
	// observabilityTimeout bounds the telemetry exporters' last flush. It runs
	// after everything else and sits outside the budget.
	observabilityTimeout = 3 * time.Second
	// flushFloor is the shortest window any step gets, so a step reached
	// after the deadline can still make one attempt.
	flushFloor = time.Second
)

// shutdownBudget is the whole time a shutdown may take: the accept grace,
// then KURRA_SHUTDOWN_TIMEOUT. Adding the grace rather than taking it out of
// the timeout leaves the listener drain its full window.
func shutdownBudget(cfg config.Config) time.Duration {
	return cfg.ShutdownAcceptGrace + cfg.ShutdownTimeout
}

// softStopTimeout is how long running jobs may keep going after shutdown
// begins before River cancels them. config.Validate keeps the budget above
// flushReserve + stopMargin, so this is always positive; a zero would mean
// "wait forever" to River.
func softStopTimeout(budget time.Duration) time.Duration {
	return budget - flushReserve
}

// listenerDrain is how long the listeners get to finish in-flight requests
// once the accept grace is over, before their connections are closed:
// KURRA_SHUTDOWN_TIMEOUT less the flush reserve.
func listenerDrain(timeout time.Duration) time.Duration {
	return timeout - flushReserve
}

// shutdownClock is the one source of the shutdown deadline. The first call to
// Deadline fixes it at that moment plus the budget, whichever path begins the
// shutdown; every later step derives its context from the same instant.
type shutdownClock struct {
	budget time.Duration
	now    func() time.Time

	once     sync.Once
	deadline time.Time
}

func newShutdownClock(budget time.Duration) *shutdownClock {
	return &shutdownClock{budget: budget, now: time.Now}
}

// Deadline returns the instant the budget runs out, starting the clock on the
// first call.
func (c *shutdownClock) Deadline() time.Time {
	c.once.Do(func() { c.deadline = c.now().Add(c.budget) })
	return c.deadline
}

// CtxBefore returns a context that ends margin before the deadline, but never
// sooner than floor from now.
func (c *shutdownClock) CtxBefore(margin, floor time.Duration) (context.Context, context.CancelFunc) {
	end := c.Deadline().Add(-margin)
	if earliest := c.now().Add(floor); end.Before(earliest) {
		end = earliest
	}
	return context.WithDeadline(context.Background(), end)
}

// Ctx returns a context that ends at the deadline, or floor from now if the
// deadline has passed.
func (c *shutdownClock) Ctx(floor time.Duration) (context.Context, context.CancelFunc) {
	return c.CtxBefore(0, floor)
}

// Share returns a context that ends after 1/parts of the time left to the
// deadline (at least floor), so one slow step cannot take the whole window of
// the steps after it.
func (c *shutdownClock) Share(parts int, floor time.Duration) (context.Context, context.CancelFunc) {
	now := c.now()
	share := max(c.Deadline().Sub(now)/time.Duration(parts), floor)
	return context.WithDeadline(context.Background(), now.Add(share))
}

// closeWithin runs fn and waits for it until ctx ends. fn keeps running if
// abandoned: pgxpool.Pool.Close and sql.DB.Close wait for connections still
// in use, and the process is about to exit anyway.
func closeWithin(ctx context.Context, name string, fn func() error) {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			slog.Error("close "+name, "err", err)
		}
	case <-ctx.Done():
		slog.Warn("close "+name+" abandoned at the shutdown deadline", "err", ctx.Err())
	}
}

// listener is one HTTP server and the channel startServer reports its exit on.
type listener struct {
	srv  *http.Server
	errc chan error
	// conns, when set, lets the connections still open at the end of the drain
	// window be reset rather than closed; see connTracker.
	conns *connTracker
	// flush, when set, holds a closed connection open until the client has the
	// data queued on it; see flushListener.
	flush *flushListener
	// forcedMsg is logged when the drain window ends before connections do.
	forcedMsg string
	// exited is set when errc has already been read.
	exited bool
}

// done is the channel to select on for the listener's exit; nil for no
// listener, which never fires.
func (l *listener) done() <-chan error {
	if l == nil {
		return nil
	}
	return l.errc
}

// drainListeners is the listeners' part of a graceful shutdown, once readiness
// is failing: it starts the clock, keeps every listener accepting for the
// accept grace, then drains them within the listener window. It reports
// whether every listener drained in time.
func drainListeners(cfg config.Config, clock *shutdownClock, listeners ...*listener) bool {
	clock.Deadline()
	slog.Info("shutdown signal received, draining in-flight requests",
		"timeout", cfg.ShutdownTimeout, "accept_grace", cfg.ShutdownAcceptGrace, "drain", listenerDrain(cfg.ShutdownTimeout))
	acceptGrace(cfg.ShutdownAcceptGrace, listeners...)
	listenCtx, cancel := clock.CtxBefore(flushReserve, flushFloor)
	defer cancel()
	return shutdownListeners(listenCtx, listeners...)
}

// acceptGrace keeps the listeners accepting and serving for grace, with
// keep-alives off: every response closes its connection, so each client's
// next request opens a new one, which a load balancer that has seen the
// instance go unready sends elsewhere. Without it, a connection routed before
// the load balancer caught up would be refused.
func acceptGrace(grace time.Duration, listeners ...*listener) {
	if grace <= 0 {
		return
	}
	for _, l := range listeners {
		l.srv.SetKeepAlivesEnabled(false)
	}
	time.Sleep(grace)
}

// shutdownListeners drains every listener at once until ctx ends, closes
// connections still open then, and waits for each serve goroutine. A response
// whose handler has returned still counts as in flight until the client has the
// data queued for it, so the drain also waits for that, within ctx. It reports
// whether every listener drained within ctx.
func shutdownListeners(ctx context.Context, listeners ...*listener) bool {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		clean = true
	)
	for _, l := range listeners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.flush.beginDrain()
			if err := l.srv.Shutdown(ctx); err != nil {
				slog.Error(l.forcedMsg, "err", err)
				l.conns.resetOnClose()
				_ = l.srv.Close()
				mu.Lock()
				clean = false
				mu.Unlock()
			}
			l.flush.wait(ctx.Done())
			if !l.exited {
				<-l.errc
			}
		}()
	}
	wg.Wait()
	return clean
}
