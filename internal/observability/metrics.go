package observability

import (
	"context"
	"fmt"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// newMeterProvider returns a real, Prometheus-backed MeterProvider (pull,
// not OTLP push — see the architecture doc's design-decisions bullet for
// why: avoids requiring an OTel Collector just to see metrics anywhere,
// matching kurra's self-hosted-first posture) when cfg.MetricsEnabled, or
// a genuine no-op MeterProvider and a nil handler otherwise.
//
// A dedicated prometheus.Registry (not the global DefaultRegisterer) keeps
// kurra's own metrics isolated from anything else that might register into
// the process-wide default registry.
func newMeterProvider(cfg Config, res *resource.Resource) (metric.MeterProvider, http.Handler, func(context.Context) error, error) {
	if !cfg.MetricsEnabled {
		return metricnoop.NewMeterProvider(), nil, noopShutdown, nil
	}

	registry := prometheus.NewRegistry()
	// WithNamespace("kurra") so every instrument any package registers —
	// cache hits/misses, upstream fetch duration, rate-limit rejections,
	// storage op duration, HTTP server metrics via otelgin — shows up as
	// kurra_* in Prometheus text output without each call site having to
	// hand-prefix its own metric names.
	exporter, err := otelprometheus.New(
		otelprometheus.WithNamespace("kurra"),
		otelprometheus.WithRegisterer(registry),
	)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build Prometheus metrics exporter: %w", err)
	}

	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(exporter),
		sdkmetric.WithResource(res),
	)
	handler := promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	return mp, handler, mp.Shutdown, nil
}
