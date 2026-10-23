package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/safego"
)

// testGoroutines returns a group over a real panic counter and a quiet log.
func testGoroutines(t *testing.T) (*safego.Group, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	counter, err := safego.PanicCounter(mp)
	if err != nil {
		t.Fatal(err)
	}
	return safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), counter), reader
}

func drainGroup(t *testing.T, g *safego.Group) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("background work did not finish: %v", err)
	}
}

type onChangeFunc = func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage)

func TestAsyncAdvisoryOnChange_NilStaysNil(t *testing.T) {
	group, _ := testGoroutines(t)
	if got := asyncAdvisoryOnChange(nil, slog.Default(), group); got != nil {
		t.Fatal("a nil onChange must stay nil so Resolver treats it as no-op")
	}
}

func TestAsyncAdvisoryOnChange_RunsDetachedFromTheCallersContext(t *testing.T) {
	group, _ := testGoroutines(t)
	type result struct {
		err         error
		hasDeadline bool
	}
	got := make(chan result, 1)
	var onChange onChangeFunc = func(ctx context.Context, _ string, _ advisory.NameVersion, _ bool, _, _ json.RawMessage) {
		_, hasDeadline := ctx.Deadline()
		got <- result{err: ctx.Err(), hasDeadline: hasDeadline}
	}
	wrapped := asyncAdvisoryOnChange(onChange, slog.Default(), group)

	callers, cancel := context.WithCancel(context.Background())
	cancel() // the request that triggered the change is already over
	wrapped(callers, "npm", advisory.NameVersion{Name: "left-pad", Version: "1.0.0"}, false, nil, nil)
	drainGroup(t, group)

	r := <-got
	if r.err != nil {
		t.Fatalf("callback context already done: %v", r.err)
	}
	if !r.hasDeadline {
		t.Fatal("callback context has no deadline")
	}
}

func TestAsyncAdvisoryOnChange_PanicIsCountedNotFatal(t *testing.T) {
	group, reader := testGoroutines(t)
	var onChange onChangeFunc = func(context.Context, string, advisory.NameVersion, bool, json.RawMessage, json.RawMessage) {
		panic("fan-out exploded")
	}
	wrapped := asyncAdvisoryOnChange(onChange, slog.Default(), group)

	wrapped(context.Background(), "npm", advisory.NameVersion{Name: "left-pad", Version: "1.0.0"}, false, nil, nil)
	drainGroup(t, group)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "goroutine.panics" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("goroutine.panics is a %T, want a sum", m.Data)
			}
			for _, dp := range sum.DataPoints {
				if v, ok := dp.Attributes.Value("name"); ok && v.AsString() == "advisory.on_change" {
					total += dp.Value
				}
			}
		}
	}
	if total != 1 {
		t.Fatalf("goroutine.panics{name=advisory.on_change} = %d, want 1", total)
	}
}
