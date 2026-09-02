package api

import (
	"context"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// TracingMiddleware returns middleware that spans every request and, when
// mp is non-nil (see Deps.MeterProvider), records the standard HTTP-server
// duration/count metrics too — otelgin.Middleware (OTel-org-maintained)
// handles both: route-pattern-based span/metric naming (bounded
// cardinality — c.FullPath(), not the raw path), status mapping, and
// extracting an incoming traceparent header, none of which is worth
// hand-rolling. tp/mp are never nil in practice — cmd/kurra always passes
// internal/observability.Providers's fields, genuine no-ops when
// tracing/metrics are disabled, so this middleware is unconditional and
// free in that case.
func TracingMiddleware(tp trace.TracerProvider, mp metric.MeterProvider) gin.HandlerFunc {
	return otelgin.Middleware("kurra", otelgin.WithTracerProvider(tp), otelgin.WithMeterProvider(mp))
}

// TraceIDHeader sets the X-Trace-Id response header from the request's
// active span, if tracing produced a real (sampled or not — the trace ID
// exists either way) one. Must run after TracingMiddleware (so a span
// already exists in context) and before anything that starts writing the
// response body. New header — kurra has no prior request/trace-
// correlation-ID convention to align with.
func TraceIDHeader() gin.HandlerFunc {
	return func(c *gin.Context) {
		if id, ok := TraceID(c.Request.Context()); ok {
			c.Header("X-Trace-Id", id)
		}
		c.Next()
	}
}

// TraceID returns the active span's trace ID as a hex string, if ctx
// carries a valid one — shared by TraceIDHeader and RequestLogger (which
// adds it to its log line, log-to-trace correlation) so both agree on what
// counts as "a real trace ID."
func TraceID(ctx context.Context) (id string, ok bool) {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return "", false
	}
	return sc.TraceID().String(), true
}
