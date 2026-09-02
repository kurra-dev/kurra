// Package observability builds and owns kurra's OpenTelemetry tracer/
// meter providers and their lifecycle — provider construction only. Each
// package that actually emits telemetry (internal/cache, internal/storage,
// internal/api, ...) builds its own spans/instruments from the
// trace.TracerProvider/metric.MeterProvider Setup returns, the same way
// internal/cache takes an internal/ratelimit.Limiter rather than importing
// something that wraps it — see the architecture doc.
package observability

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// Config configures Setup. Tracing and metrics are independently
// switchable — see internal/config.Config's TracingEnabled/MetricsAddr
// doc comments, which this is built from.
type Config struct {
	// ServiceName/ServiceVersion/Environment become the OpenTelemetry
	// resource's service.name/service.version/deployment.environment.name
	// attributes — how a trace or metric is attributed to "kurra" (vs.
	// some other service sharing the same backend) in any OTel-compliant
	// UI. Environment is cfg.Environment (KURRA_ENV) passed straight
	// through.
	ServiceName    string
	ServiceVersion string
	Environment    string

	// TracingEnabled turns on real OTLP/http trace export. false (the
	// default) makes Setup return a genuine no-op TracerProvider — every
	// instrumented call site elsewhere in the codebase stays unconditional
	// and free.
	TracingEnabled bool
	// OTLPEndpoint is the OTLP/http collector to export to, as a full URL
	// including scheme (e.g. "http://localhost:4318" for a local Jaeger —
	// see `make dev-otel` — or "https://otlp.example.com:4318" for a
	// TLS-terminated collector). The scheme picks otlptracehttp.WithInsecure
	// or not. Empty defers entirely to the exporter's own standard
	// OTEL_EXPORTER_OTLP_* environment variables. Only consulted when
	// TracingEnabled is true.
	OTLPEndpoint string
	// SampleRatio is the fraction (0..1) of traces actually sampled and
	// exported, via a ParentBased(TraceIDRatioBased) sampler. Only
	// consulted when TracingEnabled is true.
	SampleRatio float64

	// MetricsEnabled turns on the Prometheus metrics bridge — set by
	// cmd/kurra from cfg.MetricsAddr != "" (metrics and pprof share one
	// listener; see internal/config.Config.MetricsAddr). false (the
	// default) makes Setup return a genuine no-op MeterProvider and a nil
	// MetricsHandler.
	MetricsEnabled bool
}

// Providers is what Setup hands back for cmd/kurra to wire into every
// instrumented package (internal/cache.WithObservability,
// internal/storage.NewInstrumentedStore, internal/api.Deps, bunotel's
// query hook, ...) and into NewDebugMux.
type Providers struct {
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
	// MetricsHandler serves Prometheus-format output — nil when
	// Config.MetricsEnabled is false. NewDebugMux is nil-safe over this.
	MetricsHandler http.Handler
}

// noopShutdown is Setup's shutdown func for whichever signal was left
// disabled — always safe to call, never errors.
func noopShutdown(context.Context) error { return nil }

// Setup builds Providers per cfg and returns a shutdown func that flushes/
// closes whichever exporters were actually constructed — always safe to
// call exactly once, even if both signals ended up disabled. Also sets the
// OpenTelemetry global tracer/meter provider and text-map propagator, so
// any third-party integration that only reads the ambient global (e.g.
// github.com/uptrace/bun/extra/bunotel's Init, if constructed with no
// explicit provider) still works correctly — kurra's own instrumentation
// always takes providers explicitly rather than relying on this.
func Setup(ctx context.Context, cfg Config) (Providers, func(context.Context) error, error) {
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		semconv.ServiceName(cfg.ServiceName),
		semconv.ServiceVersion(cfg.ServiceVersion),
		semconv.DeploymentEnvironmentNameKey.String(cfg.Environment),
	))
	if err != nil {
		return Providers{}, noopShutdown, fmt.Errorf("observability: build resource: %w", err)
	}

	tp, shutdownTracing, err := newTracerProvider(ctx, cfg, res)
	if err != nil {
		return Providers{}, noopShutdown, fmt.Errorf("observability: tracing: %w", err)
	}
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})

	mp, metricsHandler, shutdownMetrics, err := newMeterProvider(cfg, res)
	if err != nil {
		_ = shutdownTracing(ctx)
		return Providers{}, noopShutdown, fmt.Errorf("observability: metrics: %w", err)
	}
	otel.SetMeterProvider(mp)

	providers := Providers{
		TracerProvider: tp,
		MeterProvider:  mp,
		MetricsHandler: metricsHandler,
	}
	shutdown := func(ctx context.Context) error {
		return errors.Join(shutdownTracing(ctx), shutdownMetrics(ctx))
	}
	return providers, shutdown, nil
}
