package kev

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// gaugeReadTimeout bounds the state read one metrics collection makes.
const gaugeReadTimeout = 5 * time.Second

// Sync run outcomes, the "result" attribute of the runs counter. Failed is
// counted per attempt, so one run that exhausts River's attempts adds several.
const (
	resultApplied  = "applied"
	resultNoop     = "noop"     // the catalogue was older than the applied one
	resultFailed   = "failed"   // a transient failure; River retries
	resultRejected = "rejected" // a catalogue that must not be applied; the job is cancelled
)

// Metrics reports sync health. A nil *Metrics records nothing.
type Metrics struct {
	runs metric.Int64Counter
}

// NewMetrics registers the instruments on mp. The age gauge reads the last
// success from reader when metrics are collected; an older-catalogue run
// counts as a success, so the gauge stays low while the catalogue is current.
func NewMetrics(mp metric.MeterProvider, reader Reader) (*Metrics, error) {
	meter := mp.Meter("kurra/kev")
	m := &Metrics{}
	var err error
	if m.runs, err = meter.Int64Counter("kev.sync.runs",
		metric.WithDescription("KEV catalogue sync runs by result")); err != nil {
		return nil, fmt.Errorf("kev: runs counter: %w", err)
	}
	_, err = meter.Float64ObservableGauge("kev.sync.seconds_since_success",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since the KEV catalogue sync last succeeded"),
		metric.WithFloat64Callback(func(ctx context.Context, o metric.Float64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
			defer cancel()
			st, err := reader.GetState(ctx)
			if err != nil {
				return fmt.Errorf("kev: load sync state: %w", err)
			}
			if !st.LastSuccessAt.IsZero() {
				o.Observe(time.Since(st.LastSuccessAt).Seconds())
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("kev: seconds since success gauge: %w", err)
	}
	return m, nil
}

func (m *Metrics) run(ctx context.Context, result string) {
	if m == nil {
		return
	}
	m.runs.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}
