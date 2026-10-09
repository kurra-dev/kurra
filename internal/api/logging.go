package api

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestLogger logs one line per request: method, path, status, and
// latency, plus cache_status when the handler set one (see setCacheStatus)
// and trace_id when tracing produced a real one — see TraceID —
// so a log line and its trace can be cross-referenced. Deliberately not
// headers or the request/response body — those can carry credentials
// (Authorization, HTTP Basic) or artifact bytes, neither of which belongs
// in a log line.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path

		c.Next()

		attrs := []any{
			"method", c.Request.Method,
			"path", path,
			"status", c.Writer.Status(),
			"duration", time.Since(start),
		}
		if status := c.GetString(cacheStatusKey); status != "" {
			attrs = append(attrs, "cache_status", status)
		}
		if id, ok := TraceID(c.Request.Context()); ok {
			attrs = append(attrs, "trace_id", id)
		}
		slog.InfoContext(c.Request.Context(), "http request", attrs...)
	}
}
