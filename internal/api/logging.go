package api

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestLogger logs one line per request: method, path, status, latency
// and the response bytes written, plus cache_status when the handler set one
// (see setCacheStatus), range when the client sent a Range header, aborted
// when the handler cut the connection mid-response (see abortConnection),
// and trace_id when tracing produced a real one — see TraceID — so a log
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
