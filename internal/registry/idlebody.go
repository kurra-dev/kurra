package registry

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// NewIdleBody returns rc failing with stalled, and closed, once a Read has
// waited idle for data. The timer runs only inside Read, so a reader that is
// slow to come back for more is never cut off, and a body nobody is reading
// holds no deadline. idle <= 0 returns rc as it is.
func NewIdleBody(rc io.ReadCloser, idle time.Duration, stalled error) io.ReadCloser {
	if idle <= 0 {
		return rc
	}
	b := &idleBody{rc: rc, idle: idle, stalled: stalled}
	b.timer = time.AfterFunc(idle, b.expire)
	b.timer.Stop()
	return b
}

type idleBody struct {
	rc       io.ReadCloser
	idle     time.Duration
	stalled  error
	timer    *time.Timer
	timedOut atomic.Bool
}

func (b *idleBody) expire() {
	b.timedOut.Store(true)
	_ = b.rc.Close()
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.idle)
	n, err := b.rc.Read(p)
	b.timer.Stop()
	if err != nil && err != io.EOF && b.timedOut.Load() {
		return n, b.stalled
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	return b.rc.Close()
}

type bodyIdleKey struct{}

// WithBodyIdleTimeout makes the upstream client fail the body of every
// response to a request made with the returned context with
// ErrUpstreamStalled once a read of it waits idle longer than d. It is for a
// body read whole into memory (a metadata document), where nothing else
// watches the read.
func WithBodyIdleTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, bodyIdleKey{}, d)
}

// guardBody applies the request context's body idle timeout to resp.
func guardBody(req *http.Request, resp *http.Response) {
	d, _ := req.Context().Value(bodyIdleKey{}).(time.Duration)
	if d <= 0 || resp.Body == nil || resp.Body == http.NoBody {
		return
	}
	resp.Body = NewIdleBody(resp.Body, d, ErrUpstreamStalled)
}

// StallGuard wraps base so that it applies WithBodyIdleTimeout, as the
// upstream client does, for a client built some other way.
func StallGuard(base http.RoundTripper) http.RoundTripper { return stallGuard{base} }

type stallGuard struct{ base http.RoundTripper }

func (s stallGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.base.RoundTrip(req)
	if err == nil {
		guardBody(req, resp)
	}
	return resp, err
}
