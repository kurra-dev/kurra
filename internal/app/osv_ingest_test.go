package app

import (
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// The ingest workers register with timeouts the shared client's rescue
// window (8h in Run) stays above, whether or not the sync is enabled.
func TestOSVIngestExtension_RegistersWorkersBelowRescueWindow(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		reg := jobqueue.NewRegistry()
		if err := newOSVIngestExtension(reg, nil, enabled, 1, nil, nil, nil, noop.NewMeterProvider()); err != nil {
			t.Fatalf("newOSVIngestExtension(enabled=%v): %v", enabled, err)
		}
		kinds := map[string]time.Duration{}
		for _, k := range reg.Kinds() {
			kinds[k.Kind] = k.Timeout
		}
		if got := kinds["osv.bootstrap_ecosystem"]; got != 4*time.Hour {
			t.Errorf("enabled=%v: bootstrap timeout = %s, want 4h", enabled, got)
		}
		for _, kind := range []string{"osv.bootstrap_ecosystem", "osv.delta_sync_ecosystem", "osv.delta_sync_coordinator"} {
			if _, ok := kinds[kind]; !ok {
				t.Errorf("enabled=%v: %s not registered", enabled, kind)
			}
		}
		for kind, timeout := range kinds {
			if timeout >= 8*time.Hour {
				t.Errorf("enabled=%v: %s timeout %s is not below the 8h rescue window", enabled, kind, timeout)
			}
		}
	}
}
