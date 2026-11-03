package cache

import (
	"context"
	"errors"
	"io"
	"net"

	"github.com/kurra-dev/kurra/internal/fairqueue"
	"github.com/kurra-dev/kurra/internal/registry"
)

// observeHost reports how call's request ended, err being what it returned,
// for the pause, breaker and adaptive cap its host is held to. Outcomes that
// say nothing about the host are not reported.
func (g *Gateway) observeHost(ctx context.Context, call UpstreamCall, err error) {
	c := g.inflightCaps
	if !c.fair {
		return
	}
	if o, ok := hostOutcome(ctx, err, call.Throttled); ok {
		c.hosts.Observe(upstreamHostKey(call.Artifact, call.Adapter), upstreamCaller(call.Artifact, call.Adapter), o)
	}
}

// hostOutcome classifies err, how a call made under ctx ended, for its
// host: a 429 or 503 is Throttled, pausing the caller only when the call
// honours throttling; another 5xx, a transport failure or a stalled body is
// Failed; every other answer, a 4xx included, is OK, so a tenant's bad
// credential never counts against a host others share. ok is false for an
// end that is not the host's doing: the caller leaving, or kurra's own cap
// on a body's time.
func hostOutcome(ctx context.Context, err error, pausable bool) (o fairqueue.Outcome, ok bool) {
	if err == nil {
		return fairqueue.Outcome{Kind: fairqueue.OK}, true
	}
	var st *registry.ErrUpstreamStatus
	if errors.As(err, &st) {
		switch {
		case isThrottle(st.StatusCode):
			return fairqueue.Outcome{Kind: fairqueue.Throttled, Status: st.StatusCode, Pausable: pausable, RetryAfter: st.RetryAfter}, true
		case st.StatusCode >= 500:
			return fairqueue.Outcome{Kind: fairqueue.Failed, Status: st.StatusCode}, true
		}
		return fairqueue.Outcome{Kind: fairqueue.OK, Status: st.StatusCode}, true
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, errFetchTooLong) {
		return fairqueue.Outcome{}, false
	}
	if errors.Is(err, ErrUpstreamStalled) {
		return fairqueue.Outcome{Kind: fairqueue.Failed}, true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return fairqueue.Outcome{Kind: fairqueue.Failed, Timeout: netErr.Timeout()}, true
	}
	return fairqueue.Outcome{}, false
}

// bodyEnd records how the reads of an upstream body ended.
type bodyEnd struct {
	io.ReadCloser
	err error
}

func (b *bodyEnd) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && b.err == nil {
		b.err = err
	}
	return n, err
}

// observeBody reports, for call's host, how its body's reads ended: at EOF
// it was served; a read that failed is classified as hostOutcome does; a
// body left before its end, for a spool or storage failure, says nothing.
func (g *Gateway) observeBody(ctx context.Context, call UpstreamCall, end error) {
	switch {
	case end == io.EOF:
		g.observeHost(ctx, call, nil)
	case end != nil:
		g.observeHost(ctx, call, end)
	}
}
