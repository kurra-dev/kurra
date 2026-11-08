package ocibuild

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Metrics counts build info reads. A nil *Metrics records nothing.
type Metrics struct {
	jobs     metric.Int64Counter
	upstream metric.Int64Counter
	snoozes  metric.Int64Counter
}

// NewMetrics registers the instruments on mp.
func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	meter := mp.Meter("kurra/ocibuild")
	m := &Metrics{}
	var err error
	if m.jobs, err = meter.Int64Counter("oci_build_info.jobs",
		metric.WithDescription("Build info reads by the state they ended in, or failed for one that River retries")); err != nil {
		return nil, fmt.Errorf("ocibuild: jobs counter: %w", err)
	}
	if m.upstream, err = meter.Int64Counter("oci_build_info.upstream_requests",
		metric.WithDescription("Upstream reads build info made, by kind (manifest or statement)")); err != nil {
		return nil, fmt.Errorf("ocibuild: upstream counter: %w", err)
	}
	if m.snoozes, err = meter.Int64Counter("oci_build_info.snoozes",
		metric.WithDescription("Build info reads put off, by reason")); err != nil {
		return nil, fmt.Errorf("ocibuild: snoozes counter: %w", err)
	}
	return m, nil
}

func (m *Metrics) job(ctx context.Context, outcome string) {
	if m != nil {
		m.jobs.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
	}
}

// Upstream counts one upstream read of kind; GatewaySource.Fetched.
func (m *Metrics) Upstream(ctx context.Context, kind string) {
	if m != nil {
		m.upstream.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", kind)))
	}
}

func (m *Metrics) snooze(ctx context.Context, reason string) {
	if m != nil {
		m.snoozes.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
	}
}
