package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestLogger logs one line per request: method, path, status, latency
// and the response bytes written, plus cache_status when the handler set one
// (see setCacheStatus), range when the client sent a Range header, how a
// streamed body ended (terminator, phase, ttfb and the declared
// content_length; see StreamWriter), aborted when the handler cut the
// connection mid-response (see abortConnection), truncated (with the declared
// content_length) when the body ended short of its Content-Length, and
// trace_id when tracing produced a real one — see TraceID — so a log
// line and its trace can be cross-referenced. Deliberately not other
// headers or the request/response body — those can carry credentials
// (Authorization, HTTP Basic) or artifact bytes, neither of which belongs
// in a log line.
//
// The line is written in a defer: AbortConnection ends an aborted response
// with a panic, which would otherwise skip it, and an interrupted download is
// the request most worth a line.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path

		defer func() {
			attrs := []any{
				"method", c.Request.Method,
				"path", path,
				"status", c.Writer.Status(),
				"duration", time.Since(start),
				"bytes", max(c.Writer.Size(), 0),
			}
			if status := c.GetString(cacheStatusKey); status != "" {
				attrs = append(attrs, "cache_status", status)
			}
			if rng := c.Request.Header.Get("Range"); rng != "" {
				attrs = append(attrs, "range", rng)
			}
			attrs, declaredLogged := appendTransfer(c, attrs)
			if declared, short := shortBody(c); short {
				attrs = append(attrs, "truncated", true)
				if !declaredLogged {
					attrs = append(attrs, "content_length", declared)
				}
			}
			if id, ok := TraceID(c.Request.Context()); ok {
				attrs = append(attrs, "trace_id", id)
			}
			if c.GetBool(abortConnectionKey) {
				slog.WarnContext(c.Request.Context(), "http request", append(attrs, "aborted", true)...)
				return
			}
			slog.InfoContext(c.Request.Context(), "http request", attrs...)
		}()

		c.Next()
	}
}

// appendTransfer adds how the request's streamed body ended, if it had one,
// and reports whether that included the declared content_length.
func appendTransfer(c *gin.Context, attrs []any) ([]any, bool) {
	v, ok := c.Get(transferKey)
	if !ok {
		return attrs, false
	}
	t, ok := v.(*transferRecord)
	if !ok || !t.ended {
		return attrs, false
	}
	attrs = append(attrs, "terminator", string(t.outcome.Terminator), "phase", string(t.outcome.Phase))
	if t.outcome.TTFB >= 0 {
		attrs = append(attrs, "ttfb", t.outcome.TTFB)
	}
	if t.declared < 0 {
		return attrs, false
	}
	return append(attrs, "content_length", t.declared), true
}

// shortBody reports a response that ended before the Content-Length the
// handler declared: the connection was closed under it (a drain deadline, a
// client that went away) while a handler such as http.ServeContent, which
// ignores a failed copy, still returned normally.
func shortBody(c *gin.Context) (declared int64, short bool) {
	if c.Request.Method == http.MethodHead {
		return 0, false
	}
	declared, err := strconv.ParseInt(c.Writer.Header().Get("Content-Length"), 10, 64)
	if err != nil || declared <= 0 {
		return 0, false
	}
	return declared, int64(max(c.Writer.Size(), 0)) < declared
}
