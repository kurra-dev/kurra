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
	wg  sync.WaitGroup
	err error
}

func newSingleflightGroup() *singleflightGroup {
	return &singleflightGroup{calls: make(map[string]*sfCall)}
}

// Do runs fn for key, or waits for and returns the error of an in-flight
// call already running for the same key.
func (g *singleflightGroup) Do(key string, fn func() error) error {
	g.mu.Lock()
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.err
	}

	c := &sfCall{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.calls, key)
	g.mu.Unlock()

	return c.err
}
