package cache

import (
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// defaultUpstreamIdleTimeout is how long an upstream may go without sending a
// byte before the fetch gives up on it.
const defaultUpstreamIdleTimeout = 60 * time.Second

// ErrUpstreamStalled is returned when an upstream stopped sending partway
// through a body.
var ErrUpstreamStalled = errors.New("cache: upstream stopped sending")

// WithUpstreamIdleTimeout sets how long an upstream may go without sending a
// byte of a body. Zero uses defaultUpstreamIdleTimeout; negative disables it.
func WithUpstreamIdleTimeout(d time.Duration) Option {
	return func(g *Gateway) { g.upstreamIdleTimeout = d }
}

// withIdleTimeout returns rc as it is when no timeout applies, and otherwise
// a reader that closes rc, and fails the read, if a Read waits longer than the
// timeout for data.
func (g *Gateway) withIdleTimeout(rc io.ReadCloser) io.ReadCloser {
	d := g.upstreamIdleTimeout
	if d == 0 {
		d = defaultUpstreamIdleTimeout
	}
	if d < 0 {
		return rc
	}
	r := &idleReader{rc: rc, d: d}
	r.timer = time.AfterFunc(d, r.expire)
	r.timer.Stop()
	return r
}

type idleReader struct {
	rc       io.ReadCloser
	d        time.Duration
	timer    *time.Timer
	timedOut atomic.Bool
}

func (r *idleReader) expire() {
	r.timedOut.Store(true)
	_ = r.rc.Close()
}

func (r *idleReader) Read(p []byte) (int, error) {
	r.timer.Reset(r.d)
	n, err := r.rc.Read(p)
	r.timer.Stop()
	if err != nil && err != io.EOF && r.timedOut.Load() {
		err = ErrUpstreamStalled
	}
	return n, err
}

func (r *idleReader) Close() error {
	r.timer.Stop()
	return r.rc.Close()
}
