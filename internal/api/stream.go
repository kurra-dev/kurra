package api

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/transfer"
)

// DefaultWriteIdleTimeout is how long a write of a streamed body may wait on a
// client that has stopped reading when Deps.WriteIdleTimeout is unset.
const DefaultWriteIdleTimeout = 90 * time.Second

// rearmEvery is the most often a stream moves its write deadline: moving it is
// a timer update on HTTP/1 and a message to the connection's goroutine on
// HTTP/2, too much to do for every 32 KiB.
const rearmEvery = time.Second

const transferKey = "kurra.transfer"

// streamEnv is what StreamTransfers gives every stream of a request.
type streamEnv struct {
	writeIdle time.Duration
	metrics   *transfer.Metrics
}

var defaultStreamEnv = &streamEnv{writeIdle: DefaultWriteIdleTimeout, metrics: transfer.NewMetrics(nil)}

// transferRecord is one request's streamed body: the listener's settings for
// it and, once it has ended, how. RequestLogger adds the outcome to the
// request's log line.
type transferRecord struct {
	env   *streamEnv
	start time.Time

	ended    bool
	outcome  transfer.Outcome
	declared int64
}

// StreamTransfers gives each request's streamed body the listener's write idle
// timeout and transfer metrics, and the time the request started, which time
// to first byte is measured from. It must run inside RequestLogger, which logs
// the outcome. Without it a stream uses DefaultWriteIdleTimeout and records no
// metrics.
func StreamTransfers(deps Deps) gin.HandlerFunc {
	env := &streamEnv{writeIdle: deps.WriteIdleTimeout, metrics: transfer.NewMetrics(deps.MeterProvider)}
	if env.writeIdle <= 0 {
		env.writeIdle = DefaultWriteIdleTimeout
	}
	return func(c *gin.Context) {
		c.Set(transferKey, &transferRecord{env: env, start: time.Now()})
		c.Next()
	}
}

// transferOf returns c's transfer record, adding one when StreamTransfers did
// not.
func transferOf(c *gin.Context) *transferRecord {
	if v, ok := c.Get(transferKey); ok {
		if r, ok := v.(*transferRecord); ok {
			return r
		}
	}
	r := &transferRecord{env: defaultStreamEnv, start: time.Now()}
	c.Set(transferKey, r)
	return r
}

// streamBufPool holds the copy buffers of streamed bodies: gin's writer has no
// ReadFrom, so io.Copy would allocate one per response.
var streamBufPool = sync.Pool{New: func() any {
	b := make([]byte, 32<<10)
	return &b
}}

// writeDeadline is a rolling write deadline on a response: no write may wait
// longer than the idle timeout for a client that stopped reading. A WriteTimeout
// on the server would bound the whole response instead and cut long downloads.
type writeDeadline struct {
	rc    http.ResponseController
	idle  time.Duration
	every time.Duration
	armed time.Time
	off   bool
}

func (d *writeDeadline) init(w http.ResponseWriter, idle time.Duration) {
	d.rc = *http.NewResponseController(w)
	d.idle = idle
	d.every = min(rearmEvery, idle/4)
}

// tick moves the deadline to now plus the idle timeout, unless it moved less
// than a second (a quarter of a shorter timeout) ago, and returns now. It is
// called before every write, so time spent reading the body never counts
// against the client on HTTP/1. On HTTP/2 the deadline is a timer on the
// stream, so a source that sends nothing for the whole timeout ends the
// stream; the source's own idle guards are meant to fire first. A writer that
// cannot take a deadline (a test recorder) is left unbounded.
func (d *writeDeadline) tick() time.Time {
	now := time.Now()
	if d.off || now.Sub(d.armed) < d.every {
		return now
	}
	if err := d.rc.SetWriteDeadline(now.Add(d.idle)); err != nil {
		d.off = true
		return now
	}
	d.armed = now
	return now
}

// passed reports whether the deadline had run out at now.
func (d *writeDeadline) passed(now time.Time) bool {
	return !d.off && !d.armed.IsZero() && !now.Before(d.armed.Add(d.idle))
}

// StreamOptions describe a streamed body for its outcome.
type StreamOptions struct {
	// Ecosystem labels the transfer's metrics.
	Ecosystem string
	// Source is what a failed read is blamed on when the error does not say:
	// transfer.Storage (the default) or transfer.Upstream.
	Source transfer.Terminator
	// Cache labels the transfer's metrics; empty takes it from the response's
	// cache status (see setCacheStatus).
	Cache string
	// Buffering, when set, is sent as X-Accel-Buffering on a 200 or 206
	// carrying the body.
	Buffering Buffering
}

// accelBufferingHeader tells nginx (ingress-nginx too) whether it may buffer a
// response before passing it on; proxies that do not know it ignore it.
const accelBufferingHeader = "X-Accel-Buffering"

// Buffering is a streamed body's X-Accel-Buffering hint.
type Buffering string

const (
	// BufferingAllowed marks a body checked whole before its first byte: a
	// proxy may take it as fast as kurra sends and feed a slow client itself,
	// which frees the instance sooner.
	BufferingAllowed Buffering = "yes"
	// BufferingOff marks a body checked as it streams, whose connection kurra
	// cuts when a check fails at the end: a proxy must pass it on as it comes,
	// so the client sees the cut and kurra sends at the client's pace.
	BufferingOff Buffering = "no"
)

// StreamWriter sends a response body under a rolling write deadline, counts
// what it sent and records how the transfer ended. It wraps the writer a
// handler (or http.ServeContent) writes the body to; its ReadFrom copies with
// a pooled buffer, so io.Copy into it allocates nothing. Finish ends the
// stream.
type StreamWriter struct {
	http.ResponseWriter
	c      *gin.Context
	rec    *transferRecord
	opts   StreamOptions
	labels transfer.Labels
	dl     writeDeadline
	sent   int64
	first  time.Time
	began  bool
	// hinted is set once the buffering header has been decided.
	hinted bool

	readErr  error
	writeErr error
	// late is set when the write that failed ran past the deadline.
	late bool
	// answered is set by Fail: the caller answers the failure itself.
	answered bool
}

// NewStreamWriter returns a StreamWriter over w, the response writer of c or
// a writer that wraps it.
func NewStreamWriter(c *gin.Context, w http.ResponseWriter, o StreamOptions) *StreamWriter {
	if o.Source == "" {
		o.Source = transfer.Storage
	}
	sw := &StreamWriter{ResponseWriter: w, c: c, rec: transferOf(c), opts: o}
	sw.dl.init(c.Writer, sw.rec.env.writeIdle)
	return sw
}

// Unwrap returns the wrapped writer, for http.ResponseController.
func (w *StreamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Sent is the number of body bytes written so far.
func (w *StreamWriter) Sent() int64 { return w.sent }

// begin counts the transfer as active once it has something to send.
func (w *StreamWriter) begin() {
	if w.began {
		return
	}
	w.began = true
	w.labels = transferLabels(w.c, w.opts)
	w.rec.env.metrics.Started(w.c.Request.Context(), w.labels)
}

// hint sets the buffering header, once, on a GET answered 200 or 206 with
// the content.
func (w *StreamWriter) hint(code int) {
	if w.hinted {
		return
	}
	w.hinted = true
	if w.opts.Buffering == "" || w.answered || w.c.Request.Method != http.MethodGet {
		return
	}
	if code == http.StatusOK || code == http.StatusPartialContent {
		w.Header().Set(accelBufferingHeader, string(w.opts.Buffering))
	}
}

// hintImplicit is hint for a status not sent through WriteHeader: the one the
// response will go out with, unless its header is already sent.
func (w *StreamWriter) hintImplicit() {
	if w.hinted {
		return
	}
	if w.c.Writer.Written() {
		w.hinted = true
		return
	}
	w.hint(w.c.Writer.Status())
}

// WriteHeader sends the status, with the buffering header when it carries the
// content.
func (w *StreamWriter) WriteHeader(code int) {
	w.hint(code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *StreamWriter) Write(p []byte) (int, error) {
	w.hintImplicit()
	w.begin()
	now := w.dl.tick()
	if w.first.IsZero() {
		w.first = now
	}
	n, err := w.ResponseWriter.Write(p)
	w.sent += int64(n)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err != nil && w.writeErr == nil {
		w.writeErr = err
		w.late = w.dl.passed(time.Now())
	}
	return n, err
}

// ReadFrom copies src to the response until EOF or the first error, which it
// keeps for Finish.
func (w *StreamWriter) ReadFrom(src io.Reader) (int64, error) {
	w.begin()
	bp := streamBufPool.Get().(*[]byte)
	defer streamBufPool.Put(bp)
	buf := *bp
	var written int64
	for {
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := w.Write(buf[:nr])
			written += int64(nw)
			if werr != nil {
				return written, werr
			}
		}
		if rerr == io.EOF {
			return written, nil
		}
		if rerr != nil {
			if w.readErr == nil {
				w.readErr = rerr
			}
			return written, rerr
		}
	}
}

// Fail records err as what kept the body from being sent, for a caller that
// answers it with a status of its own: Finish then records the transfer as
// ended at that point and leaves the connection alone.
func (w *StreamWriter) Fail(err error) {
	if w.readErr == nil {
		w.readErr = err
	}
	w.answered = true
}

// Finish ends the stream. The deadline is moved once more so the final flush,
// which happens after the handler returns, is bounded too. A read or write that
// failed, or a body that ended short of its Content-Length, cuts the
// connection (see abortConnection) unless Fail was called: the status is
// already sent, and the client must not take what it got as complete. The
// outcome is recorded for the request log and the transfer metrics. It returns
// the error that ended the transfer.
func (w *StreamWriter) Finish() error {
	if w.began {
		w.dl.tick()
	}
	declared := w.declared()
	err := w.err(declared)
	if err != nil && !w.answered {
		abortConnection(w.c)
	}
	if err == nil {
		w.hintImplicit() // an empty body sent no Write
	}
	w.record(err, declared)
	return err
}

func (w *StreamWriter) err(declared int64) error {
	switch {
	case w.writeErr != nil:
		return w.writeErr
	case w.readErr != nil:
		return w.readErr
	case declared >= 0 && w.sent < declared:
		return fmt.Errorf("%w: sent %d of %d bytes", io.ErrUnexpectedEOF, w.sent, declared)
	}
	return nil
}

// declared is the body length the response announced, or -1: none, a HEAD,
// or a status whose body is not the content.
func (w *StreamWriter) declared() int64 {
	if w.answered || w.c.Request.Method == http.MethodHead {
		return -1
	}
	if s := w.c.Writer.Status(); s != http.StatusOK && s != http.StatusPartialContent {
		return -1
	}
	n, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// record files the outcome with the request and the transfer metrics. Only a
// body that is the content counts: a HEAD, or an error page a handler such as
// http.ServeContent wrote, is not a transfer.
func (w *StreamWriter) record(err error, declared int64) {
	ctx := w.c.Request.Context()
	metrics := w.rec.env.metrics
	if w.began {
		metrics.Stopped(ctx, w.labels)
	}
	if w.c.Request.Method == http.MethodHead {
		return
	}
	if s := w.c.Writer.Status(); !w.answered && (s < 200 || s > 299) {
		return
	}
	if !w.began {
		w.labels = transferLabels(w.c, w.opts)
	}
	side := sideRead
	if w.writeErr != nil {
		side = sideWrite
		if w.late {
			side = sideWriteLate
		}
	}
	term, phase := classifyTransfer(ctx, err, side, w.opts.Source, w.sent, declared)
	now := time.Now()
	o := transfer.Outcome{Terminator: term, Phase: phase, Sent: w.sent, Duration: now.Sub(w.rec.start), TTFB: -1}
	if !w.first.IsZero() {
		o.TTFB = w.first.Sub(w.rec.start)
	}
	w.rec.ended, w.rec.outcome, w.rec.declared = true, o, declared
	metrics.Record(ctx, w.labels, o)
}

// StreamBody copies body to c's response through a StreamWriter and finishes
// it, returning the bytes written and the error that cut the transfer, if any.
func StreamBody(c *gin.Context, body io.Reader, o StreamOptions) (int64, error) {
	w := NewStreamWriter(c, c.Writer, o)
	_, _ = w.ReadFrom(body)
	err := w.Finish()
	return w.sent, err
}

// noteOpenFailure records a transfer that failed before its first byte, for a
// caller that answers err with a status. A missing artifact is not a failed
// transfer and is not recorded.
func noteOpenFailure(c *gin.Context, err error, o StreamOptions) {
	if err == nil || isNotFound(err) {
		return
	}
	w := NewStreamWriter(c, c.Writer, o)
	w.Fail(err)
	_ = w.Finish()
}
