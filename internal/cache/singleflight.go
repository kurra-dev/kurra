package cache

import (
	"context"
	"fmt"

	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/shardmap"
)

// singleflightGroup deduplicates concurrent identical work by key: the
// first caller for a key starts fn; any caller that arrives while that's in
// flight receives the same result instead of starting fn itself. See
// Gateway.deliver's use of this to coalesce N simultaneous cold-cache requests
// for the same artifact into one upstream fetch.
//
// fn runs on a goroutine of its own, not on any caller's, and every caller,
// the first one included, waits on its own context. A caller that leaves stops
// waiting at once and the call carries on for the others; one nobody waits on
// any more still runs to the end, so what it produces (a cached file, a
// metadata copy) is there for the next request. If fn panics, the key is
// released and every caller gets an error.
//
// The in-flight calls are held in a sharded map, so unrelated keys do not queue
// on one lock; only callers of the same key meet.
type singleflightGroup struct {
	calls *shardmap.Map[*sfCall]
	// start runs fn on a goroutine of its own, with ctx's values but not its
	// cancellation.
	start func(ctx context.Context, fn func(context.Context))
}

type sfCall struct {
	done   chan struct{}
	result any
	err    error
}

// wait blocks until the call finishes or ctx ends.
func (c *sfCall) wait(ctx context.Context) (any, error) {
	select {
	case <-c.done:
		return c.result, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// newSingleflightGroup returns a group whose calls run on a private
// safego.Group that nothing waits on, and are never stopped. A Gateway's
// groups run on its own goroutines instead; see Gateway.goDetached.
func newSingleflightGroup() *singleflightGroup {
	goroutines := safego.NewGroup(nil, nil)
	return newSingleflightGroupOn(func(ctx context.Context, fn func(context.Context)) {
		goDetached(goroutines, "cache.coalesced", context.Background(), ctx, fn)
	})
}

func newSingleflightGroupOn(start func(ctx context.Context, fn func(context.Context))) *singleflightGroup {
	return &singleflightGroup{calls: shardmap.New[*sfCall](shardmap.DefaultShards), start: start}
}

// goDetached runs fn on goroutines under name, with ctx's values but not its
// cancellation: fn's context ends only when stop does. The request's inbound
// slot stays with the request.
func goDetached(goroutines *safego.Group, name string, stop, ctx context.Context, fn func(context.Context)) {
	goroutines.Go(withoutInboundSlot(context.WithoutCancel(ctx)), name, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if stop.Err() != nil {
			cancel()
		}
		defer context.AfterFunc(stop, cancel)()
		fn(ctx)
	})
}

// Do is DoCtx without a context to bound the wait.
func (g *singleflightGroup) Do(key string, fn func() error) error {
	return g.DoCtx(context.Background(), key, func(context.Context) error { return fn() })
}

// DoCtx runs fn for key, or waits for and returns the error of an in-flight
// call already running for the same key. fn gets the call's own context, not
// ctx. A caller returns ctx's error as soon as ctx ends; the call carries on.
func (g *singleflightGroup) DoCtx(ctx context.Context, key string, fn func(context.Context) error) error {
	_, err := g.doValueCtx(ctx, key, func(ctx context.Context) (any, error) { return nil, fn(ctx) })
	return err
}

// doValueCtx is DoCtx, but for callers that need fn's produced value back too,
// not just success/failure — see singleflightDoValue, the typed wrapper
// callers actually use.
func (g *singleflightGroup) doValueCtx(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	if c, ok := g.calls.Load(key); ok {
		return c.wait(ctx)
	}
	c := &sfCall{done: make(chan struct{})}
	if existing, loaded := g.calls.LoadOrStore(key, c); loaded {
		return existing.wait(ctx)
	}
	g.start(ctx, func(ctx context.Context) { g.run(ctx, key, c, fn) })
	return c.wait(ctx)
}

// run calls fn for c and publishes its result. A panic is recorded as c's
// error and carries on to the goroutine's own recovery. ctx ends only with
// the stop context, so a call that failed after it ended is ErrFillStopped,
// whatever the failure looked like.
func (g *singleflightGroup) run(ctx context.Context, key string, c *sfCall, fn func(context.Context) (any, error)) {
	finished := false
	defer func() {
		if !finished {
			c.err = fmt.Errorf("cache: coalesced call for %q panicked", key)
		}
		g.calls.Delete(key)
		close(c.done)
	}()
	c.result, c.err = fn(ctx)
	if c.err != nil && ctx.Err() != nil {
		c.result, c.err = nil, ErrFillStopped
	}
	finished = true
}

// singleflightDoValue is doValueCtx with a concrete return type, for callers
// that need the value a coalesced call produced — e.g.
// Gateway.FetchMetadataLive, where every coalesced caller needs the same
// fetched body back, not just to know the fetch succeeded.
func singleflightDoValue[T any](ctx context.Context, g *singleflightGroup, key string, fn func(context.Context) (T, error)) (T, error) {
	v, err := g.doValueCtx(ctx, key, func(ctx context.Context) (any, error) { return fn(ctx) })
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}
