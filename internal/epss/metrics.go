package epss

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// gaugeReadTimeout bounds the state read one metrics collection makes.
const gaugeReadTimeout = 5 * time.Second

// Sync run outcomes, the "result" attribute of the runs counter.
const (
	resultApplied = "applied"
	resultNoop    = "noop"
	resultSkipped = "skipped"
	resultFailed  = "failed"
)

// Metrics reports sync health. A nil *Metrics records nothing.
type Metrics struct {
	runs    metric.Int64Counter
	badRows metric.Int64Counter
}

// NewMetrics registers the instruments on mp. The age gauge reads the last
// success from store when metrics are collected; a no-op success counts, so
// the gauge stays low while the feed has not advanced.
func NewMetrics(mp metric.MeterProvider, store Store) (*Metrics, error) {
	meter := mp.Meter("kurra/epss")
	m := &Metrics{}
	var err error
	if m.runs, err = meter.Int64Counter("epss.sync.runs",
		metric.WithDescription("EPSS sync runs by result")); err != nil {
		return nil, fmt.Errorf("epss: runs counter: %w", err)
	}
	if m.badRows, err = meter.Int64Counter("epss.sync.bad_rows",
		metric.WithDescription("Unusable rows seen in EPSS feeds")); err != nil {
		return nil, fmt.Errorf("epss: bad rows counter: %w", err)
	}
	_, err = meter.Float64ObservableGauge("epss.sync.seconds_since_success",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since the EPSS sync last succeeded"),
		metric.WithFloat64Callback(func(ctx context.Context, o metric.Float64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
			defer cancel()
			st, err := store.GetState(ctx)
			if err != nil {
				return fmt.Errorf("epss: load sync state: %w", err)
			}
			if !st.LastSuccessAt.IsZero() {
				o.Observe(time.Since(st.LastSuccessAt).Seconds())
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("epss: seconds since success gauge: %w", err)
	}
	return m, nil
}

func (m *Metrics) run(ctx context.Context, result string) {
	if m == nil {
		return
	}
	m.runs.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *Metrics) bad(ctx context.Context, n int) {
	if m == nil || n == 0 {
		return
	}
	m.badRows.Add(ctx, int64(n))
}
