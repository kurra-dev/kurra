package cache

import "sync"

// singleflightGroup deduplicates concurrent identical work by key: the
// first caller for a key runs fn to completion; any caller that arrives
// while that's in flight blocks and receives the same result instead of
// running fn itself. See Gateway.fetch's use of this to coalesce N
// simultaneous cold-cache requests for the same artifact into one upstream
// fetch — the architecture doc.
type singleflightGroup struct {
	mu    sync.Mutex
	calls map[string]*sfCall
}

type sfCall struct {
	wg     sync.WaitGroup
	result any
	err    error
}

func newSingleflightGroup() *singleflightGroup {
	return &singleflightGroup{calls: make(map[string]*sfCall)}
}

// Do runs fn for key, or waits for and returns the error of an in-flight
// call already running for the same key.
func (g *singleflightGroup) Do(key string, fn func() error) error {
	_, err := g.doValue(key, func() (any, error) { return nil, fn() })
	return err
}

// doValue is Do, but for callers that need fn's produced value back too,
// not just success/failure — see singleflightDoValue, the typed wrapper
// callers actually use.
func (g *singleflightGroup) doValue(key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.result, c.err
	}

	c := &sfCall{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	c.result, c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()

	return c.result, c.err
}

// singleflightDoValue is doValue with a concrete return type, for callers
// that need the value a coalesced call produced — e.g.
// Gateway.FetchMetadataLive, where every coalesced caller needs the same
// fetched body back, not just to know the fetch succeeded.
func singleflightDoValue[T any](g *singleflightGroup, key string, fn func() (T, error)) (T, error) {
	v, err := g.doValue(key, func() (any, error) { return fn() })
	if err != nil {
		var zero T
		return zero, err
	}
	return v.(T), nil
}
