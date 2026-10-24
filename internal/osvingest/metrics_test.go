package osvingest

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/osv"
)

func collect(t *testing.T, r *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func TestMetrics_AgeGaugeFailuresAndBootstrapDuration(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, LastFullSyncAt: time.Now().Add(-3 * time.Hour), LastCheckedAt: time.Now().Add(-time.Minute)}
	store.syncStates["PyPI"] = osv.SyncState{Enabled: true} // never succeeded: not reported
	store.syncStates["Go"] = osv.SyncState{Enabled: false, LastFullSyncAt: time.Now()}

	reader := sdkmetric.NewManualReader()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), store)
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	m.failure(context.Background(), "npm", "bootstrap")
	m.bootstrapped(context.Background(), "npm", 90*time.Second)

	got := collect(t, reader)

	gauge, ok := got["osv.sync.seconds_since_success"].Data.(metricdata.Gauge[float64])
	if !ok || len(gauge.DataPoints) != 1 {
		t.Fatalf("gauge = %+v, want one data point (enabled ecosystems that have succeeded)", got["osv.sync.seconds_since_success"].Data)
	}
	if v := gauge.DataPoints[0].Value; v < 30 || v > 300 {
		t.Errorf("seconds since success = %v, want about the 1 minute since the last check", v)
	}
	if sum, ok := got["osv.sync.failures"].Data.(metricdata.Sum[int64]); !ok || len(sum.DataPoints) != 1 || sum.DataPoints[0].Value != 1 {
		t.Errorf("failures = %+v, want one", got["osv.sync.failures"].Data)
	}
	if h, ok := got["osv.bootstrap.duration"].Data.(metricdata.Histogram[float64]); !ok || len(h.DataPoints) != 1 || h.DataPoints[0].Sum != 90 {
		t.Errorf("bootstrap duration = %+v, want one 90s sample", got["osv.bootstrap.duration"].Data)
	}
}

func TestMetrics_NilRecordsNothing(t *testing.T) {
	var m *Metrics
	m.failure(context.Background(), "npm", "delta")
	m.bootstrapped(context.Background(), "npm", time.Second)
}
