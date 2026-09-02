package observability

import (
	"context"
	"fmt"
	"net/url"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// newTracerProvider returns a real OTLP/http-exporting TracerProvider when
// cfg.TracingEnabled, or a genuine no-op one otherwise — see
// Config.TracingEnabled's doc. The no-op path costs nothing at any
// instrumented call site: tracer.Start on a noop.Tracer is a cheap
// allocation-free no-op, not a runtime branch every caller has to know
// about.
func newTracerProvider(ctx context.Context, cfg Config, res *resource.Resource) (trace.TracerProvider, func(context.Context) error, error) {
	if !cfg.TracingEnabled {
		return tracenoop.NewTracerProvider(), noopShutdown, nil
	}

	var opts []otlptracehttp.Option
	if cfg.OTLPEndpoint != "" {
		u, err := url.Parse(cfg.OTLPEndpoint)
		if err != nil {
			return nil, nil, fmt.Errorf("parse OTLP exporter endpoint %q: %w", cfg.OTLPEndpoint, err)
		}
		opts = append(opts, otlptracehttp.WithEndpoint(u.Host))
		if u.Scheme == "http" {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
	}
	// cfg.OTLPEndpoint empty: pass no endpoint option at all, deferring to
	// otlptracehttp's own OTEL_EXPORTER_OTLP_*/OTEL_EXPORTER_OTLP_TRACES_*
	// environment-variable resolution (falling back to "localhost:4318" if
	// none of those are set either) — see Config.OTLPEndpoint's doc.
	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("build OTLP trace exporter: %w", err)
	}

	ratio := cfg.SampleRatio
	switch {
	case ratio < 0:
		ratio = 0
	case ratio > 1:
		ratio = 1
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
	)
	return tp, tp.Shutdown, nil
}
