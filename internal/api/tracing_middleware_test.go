package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestTraceIDHeader_PresentWithRealTracer(t *testing.T) {
	tp := sdktrace.NewTracerProvider() // always-sample by default; no exporter needed for this assertion

	engine := gin.New()
	engine.Use(TracingMiddleware(tp, noop.NewMeterProvider()), TraceIDHeader())
	engine.GET("/test", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if id := rec.Header().Get("X-Trace-Id"); id == "" {
		t.Fatal("expected a non-empty X-Trace-Id header when a real tracer is wired")
	}
}

func TestTraceIDHeader_AbsentWithNoopTracer(t *testing.T) {
	engine := gin.New()
	engine.Use(TracingMiddleware(tracenoop.NewTracerProvider(), noop.NewMeterProvider()), TraceIDHeader())
	engine.GET("/test", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if id := rec.Header().Get("X-Trace-Id"); id != "" {
		t.Fatalf("expected no X-Trace-Id header with the default no-op tracer, got %q", id)
	}
}
