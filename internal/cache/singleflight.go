package cache

import (
	"context"
	"fmt"

	"github.com/kurra-dev/kurra/internal/shardmap"
)

// singleflightGroup deduplicates concurrent identical work by key: the
// first caller for a key runs fn to completion; any caller that arrives
// while that's in flight blocks and receives the same result instead of
// running fn itself. See Gateway.fetch's use of this to coalesce N
// simultaneous cold-cache requests for the same artifact into one upstream
// fetch — the architecture doc.
//
// A follower stops waiting when its own context ends. If fn panics, the key
// is released, the followers get an error and the leader's panic carries on.
//
// The in-flight calls are held in a sharded map, so unrelated keys do not queue
// on one lock; only callers of the same key meet.
type singleflightGroup struct {
	calls *shardmap.Map[*sfCall]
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

func newSingleflightGroup() *singleflightGroup {
	return &singleflightGroup{calls: shardmap.New[*sfCall](shardmap.DefaultShards)}
}

// Do is DoCtx without a context to bound the wait.
func (g *singleflightGroup) Do(key string, fn func() error) error {
	return g.DoCtx(context.Background(), key, fn)
}

// DoCtx runs fn for key, or waits for and returns the error of an in-flight
// call already running for the same key. A waiting caller returns ctx's error
// as soon as ctx ends; the call it was waiting on carries on.
func (g *singleflightGroup) DoCtx(ctx context.Context, key string, fn func() error) error {
	_, err := g.doValueCtx(ctx, key, func() (any, error) { return nil, fn() })
	return err
}

// doValueCtx is DoCtx, but for callers that need fn's produced value back too,
// not just success/failure — see singleflightDoValue, the typed wrapper
// callers actually use.
func (g *singleflightGroup) doValueCtx(ctx context.Context, key string, fn func() (any, error)) (any, error) {
	if c, ok := g.calls.Load(key); ok {
		return c.wait(ctx)
	}
	c := &sfCall{done: make(chan struct{})}
	if existing, loaded := g.calls.LoadOrStore(key, c); loaded {
		return existing.wait(ctx)
	}

	finished := false
	defer func() {
		if !finished {
			c.err = fmt.Errorf("cache: coalesced call for %q panicked", key)
		}
		g.calls.Delete(key)
		close(c.done)
	}()
	c.result, c.err = fn()
	finished = true
	return c.result, c.err
}

// singleflightDoValue is doValueCtx with a concrete return type, for callers
// that need the value a coalesced call produced — e.g.
// Gateway.FetchMetadataLive, where every coalesced caller needs the same
// fetched body back, not just to know the fetch succeeded.
func singleflightDoValue[T any](ctx context.Context, g *singleflightGroup, key string, fn func() (T, error)) (T, error) {
	v, err := g.doValueCtx(ctx, key, func() (any, error) { return fn() })
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}
