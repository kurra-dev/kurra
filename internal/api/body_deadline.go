package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// DefaultBodyIdleTimeout is how long a request body may go without sending a
// byte when Deps.BodyIdleTimeout is zero.
const DefaultBodyIdleTimeout = 60 * time.Second

// ErrBodyStalled is returned by a request body read once the client stopped
// sending: nothing arrived within the idle timeout, the body arrived slower
// than the minimum rate, or LimitBody's deadline for the whole body passed.
// The error also matches os.ErrDeadlineExceeded.
var ErrBodyStalled = errors.New("request body stalled")

const bodyDeadlineKey = "kurra.body_deadline"

// maxRearm is how stale the armed read deadline may get before a read moves
// it: the deadline is moved at most this often, not on every read.
const maxRearm = time.Second

// bodyReadDeadline bounds how long a request body may stall, for every
// request that has one. Each read of the body that waits for the client must
// see data within the idle timeout; the deadline moves forward as bytes
// arrive, so an upload of any size and length succeeds as long as it keeps
// moving. With a minimum rate set, a body that keeps moving but delivers
// less than that over a window of the idle timeout's length (counting only
// the time spent waiting on the client) fails too.
//
// Time the handler spends before its first read or between reads does not
// count. Once the body is read to its end the deadline is left alone and
// net/http clears it, so it never cuts a handler that is still working. A
// failed read ends the request: its context is cancelled with cause
// ErrBodyStalled (over HTTP/1.1 net/http has usually cancelled it already),
// and the connection is closed after the response. A writer that cannot take
// a read deadline (a test recorder) is left as it is.
func bodyReadDeadline(deps Deps) gin.HandlerFunc {
	idle := deps.BodyIdleTimeout
	if idle <= 0 {
		idle = DefaultBodyIdleTimeout
	}
	minRate := max(deps.BodyMinRate, 0)
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Body == http.NoBody {
			return
		}
		ctl := http.NewResponseController(c.Writer)
		if ctl.SetReadDeadline(time.Time{}) != nil {
			return
		}
		ctx, cancel := context.WithCancelCause(c.Request.Context())
		defer cancel(nil)
		b := &deadlineBody{rc: c.Request.Body, ctl: ctl, cancel: cancel, idle: idle, rearm: min(maxRearm, idle/4), minRate: minRate, start: time.Now(), armedAt: -1}
		c.Request = c.Request.WithContext(ctx)
		c.Request.Body = b
		c.Set(bodyDeadlineKey, b)
		c.Writer = &stallStatusWriter{ResponseWriter: c.Writer, body: b}
		defer func() {
			if reason := b.failed.Load(); reason != stallNone {
				slog.WarnContext(c.Request.Context(), "request body stalled", "method", c.Request.Method, "path", c.Request.URL.Path,
					"reason", stallReasons[reason], "bytes", b.n.Load(), "idle_timeout", idle)
			}
		}()
		c.Next()
	}
}

const (
	stallNone int32 = iota
	stallIdle
	stallDeadline
	stallSlow
)

var stallReasons = [...]string{stallIdle: "idle", stallDeadline: "deadline", stallSlow: "slow"}

// deadlineBody is a request body that keeps the connection's read deadline
// ahead of each read. Reads are not concurrent, as for any io.Reader; the
// fields shared with LimitBody and the log line are atomic.
type deadlineBody struct {
	rc      io.ReadCloser
	ctl     *http.ResponseController
	idle    time.Duration
	rearm   time.Duration
	minRate int64
	cancel  context.CancelCauseFunc
	start   time.Time

	armedAt    time.Duration // since start; negative before the first read
	armedLimit int64
	done       bool
	err        error         // the failure every later read returns
	waited     time.Duration // spent in reads in the current rate window
	winBytes   int64

	n      atomic.Int64
	limit  atomic.Int64 // unix nanoseconds of LimitBody's deadline; 0 for none
	failed atomic.Int32
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	if b.done {
		return b.rc.Read(p)
	}
	if b.err != nil {
		return 0, b.err
	}
	now := time.Since(b.start)
	if limit := b.limit.Load(); b.armedAt < 0 || now-b.armedAt >= b.rearm || limit != b.armedLimit {
		deadline := b.start.Add(now + b.idle)
		if limit != 0 && limit < deadline.UnixNano() {
			deadline = time.Unix(0, limit)
		}
		_ = b.ctl.SetReadDeadline(deadline)
		b.armedAt, b.armedLimit = now, limit
	}
	n, err := b.rc.Read(p)
	b.n.Add(int64(n))
	switch {
	case err == io.EOF:
		// net/http now clears the deadline to watch the connection; moving it
		// again would end the request.
		b.done = true
	case err != nil:
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if b.armedLimit != 0 && time.Now().UnixNano() >= b.armedLimit {
				return n, b.fail(stallDeadline, "it was not received in time", err)
			}
			return n, b.fail(stallIdle, fmt.Sprintf("no data for %s", b.idle), err)
		}
	case b.minRate > 0:
		b.waited += time.Since(b.start) - now
		b.winBytes += int64(n)
		if b.waited >= b.idle {
			if float64(b.winBytes) < float64(b.minRate)*b.waited.Seconds() {
				// Nothing more is read from this connection; net/http
				// closes it after the response.
				_ = b.ctl.SetReadDeadline(time.Unix(1, 0))
				return n, b.fail(stallSlow, fmt.Sprintf("slower than %d bytes per second", b.minRate), os.ErrDeadlineExceeded)
			}
			b.waited, b.winBytes = 0, 0
		}
	}
	return n, err
}

func (b *deadlineBody) fail(reason int32, why string, cause error) error {
	b.failed.CompareAndSwap(stallNone, reason)
	b.cancel(ErrBodyStalled)
	b.err = fmt.Errorf("%w: %s: %w", ErrBodyStalled, why, cause)
	return b.err
}

func (b *deadlineBody) Close() error { return b.rc.Close() }

// stallStatusWriter answers 408 Request Timeout for an error response written
// after the request's body stalled: whatever the handler made of the failed
// read, the client stopped sending.
type stallStatusWriter struct {
	gin.ResponseWriter
	body *deadlineBody
}

func (w *stallStatusWriter) WriteHeader(code int) {
	if code >= http.StatusBadRequest && w.body.failed.Load() != stallNone {
		code = http.StatusRequestTimeout
	}
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *stallStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// limitTo caps the read deadline at t from the next read on.
func (b *deadlineBody) limitTo(t time.Time) { b.limit.Store(t.UnixNano()) }
