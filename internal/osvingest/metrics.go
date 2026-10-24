package osvingest

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/osv"
)

// gaugeReadTimeout bounds the sync-state reads one metrics collection makes.
const gaugeReadTimeout = 5 * time.Second

// Metrics reports sync health. A nil *Metrics records nothing.
type Metrics struct {
	failures          metric.Int64Counter
	bootstrapDuration metric.Float64Histogram
}

// NewMetrics registers the instruments on mp. The age gauge reads sync state
// from store when metrics are collected, and reports an ecosystem only once
// it has succeeded at least once.
func NewMetrics(mp metric.MeterProvider, store osv.Store) (*Metrics, error) {
	meter := mp.Meter("kurra/osvingest")
	m := &Metrics{}
	var err error
	if m.failures, err = meter.Int64Counter("osv.sync.failures",
		metric.WithDescription("Failed OSV bootstrap and delta job attempts")); err != nil {
		return nil, fmt.Errorf("osvingest: failures counter: %w", err)
	}
	if m.bootstrapDuration, err = meter.Float64Histogram("osv.bootstrap.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Wall-clock time of a successful OSV ecosystem bootstrap")); err != nil {
		return nil, fmt.Errorf("osvingest: bootstrap duration histogram: %w", err)
	}
	_, err = meter.Float64ObservableGauge("osv.sync.seconds_since_success",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since an enabled OSV ecosystem last synced or checked successfully"),
		metric.WithFloat64Callback(func(ctx context.Context, o metric.Float64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
			defer cancel()
			ecosystems, err := store.ListEnabledEcosystems(ctx)
			if err != nil {
				return fmt.Errorf("osvingest: list enabled ecosystems: %w", err)
			}
			for _, eco := range ecosystems {
				state, ok, err := store.GetSyncState(ctx, eco)
				if err != nil {
					return fmt.Errorf("osvingest: load sync state for %s: %w", eco, err)
				}
				if !ok {
					continue
				}
				if last := lastSuccess(state); !last.IsZero() {
					o.Observe(time.Since(last).Seconds(), metric.WithAttributes(attribute.String("ecosystem", eco)))
				}
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("osvingest: seconds since success gauge: %w", err)
	}
	return m, nil
}

// lastSuccess is the newest time anything for the ecosystem succeeded.
func lastSuccess(s osv.SyncState) time.Time {
	return maxTime(s.LastFullSyncAt, s.LastDeltaSyncAt, s.LastCheckedAt)
}

func maxTime(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (m *Metrics) failure(ctx context.Context, ecosystem, job string) {
	if m == nil {
		return
	}
	m.failures.Add(ctx, 1, metric.WithAttributes(attribute.String("ecosystem", ecosystem), attribute.String("job", job)))
}

func (m *Metrics) bootstrapped(ctx context.Context, ecosystem string, d time.Duration) {
	if m == nil {
		return
	}
	m.bootstrapDuration.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String("ecosystem", ecosystem)))
}
