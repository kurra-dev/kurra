package cache

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// sumDataPoints returns the int64 Sum data points for the named metric, if
// present in rm — nil if the metric was never recorded.
func sumDataPoints(t *testing.T, rm *metricdata.ResourceMetrics, name string) []metricdata.DataPoint[int64] {
	t.Helper()
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("metric %q is not a Sum[int64]: %T", name, m.Data)
			}
			return sum.DataPoints
		}
	}
	return nil
}

func attrString(dp metricdata.DataPoint[int64], key string) (string, bool) {
	v, ok := dp.Attributes.Value(attribute.Key(key))
	if !ok {
		return "", false
	}
	return v.AsString(), true
}

func TestGateway_RecordsCacheHitMissMetrics(t *testing.T) {
	store := memstore.New()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	defer func() { _ = mp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, storagetest.Shared{Store: store}, WithObservability(tp, mp))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	// Miss, then hit.
	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter); err != nil {
		t.Fatalf("Fetch (miss): %v", err)
	}
	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter); err != nil {
		t.Fatalf("Fetch (hit): %v", err)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}

	dps := sumDataPoints(t, &rm, "kurra/cache.requests")
	if dps == nil {
		dps = sumDataPoints(t, &rm, "cache.requests")
	}
	if len(dps) == 0 {
		t.Fatalf("no cache.requests data points recorded")
	}

	var hitCount, missCount int64
	for _, dp := range dps {
		result, _ := attrString(dp, "result")
		switch result {
		case "hit":
			hitCount += dp.Value
		case "miss":
			missCount += dp.Value
		}
	}
	if hitCount != 1 {
		t.Errorf("hit count = %d, want 1", hitCount)
	}
	if missCount != 1 {
		t.Errorf("miss count = %d, want 1", missCount)
	}
}

func TestGateway_PopulateSpanIsChildOfTriggeringCaller(t *testing.T) {
	store := memstore.New()

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, storagetest.Shared{Store: store}, WithObservability(tp, sdkmetric.NewMeterProvider()))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	// The triggering request runs inside its own span, exactly like a real
	// HTTP request would (see internal/api's TracingMiddleware) — populate
	// should nest under it as a real child span, same trace ID, so an
	// operator following the trace ID off the HTTP response sees the whole
	// story in one trace (see populate's doc comment).
	tracer := tp.Tracer("test")
	ctx, callerSpan := tracer.Start(context.Background(), "test-request")
	if _, _, err := gw.FetchWithAdapter(ctx, principal, art, adapter); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	callerSpan.End()

	var populateSpan sdktrace.ReadOnlySpan
	for _, s := range recorder.Ended() {
		if s.Name() == "cache.populate" {
			populateSpan = s
			break
		}
	}
	if populateSpan == nil {
		t.Fatal("no cache.populate span recorded")
	}
	if len(populateSpan.Links()) != 0 {
		t.Errorf("cache.populate span has %d links, want 0 — trace continuation should use a real parent, not a link", len(populateSpan.Links()))
	}
	if populateSpan.SpanContext().TraceID() != callerSpan.SpanContext().TraceID() {
		t.Errorf("cache.populate trace ID = %s, want caller's trace ID %s (single trace end-to-end)", populateSpan.SpanContext().TraceID(), callerSpan.SpanContext().TraceID())
	}
	if populateSpan.Parent().SpanID() != callerSpan.SpanContext().SpanID() {
		t.Errorf("cache.populate parent span ID = %s, want caller's %s", populateSpan.Parent().SpanID(), callerSpan.SpanContext().SpanID())
	}
}

// A cold fetch publishes its staged object once, and the time that took is
// recorded, so the price of staging shows up on a dashboard.
func TestGateway_RecordsPromoteDuration(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	reg := registry.NewManager()
	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithObservability(sdktrace.NewTracerProvider(), mp))

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	for range 2 { // a miss, then a hit: only the miss promotes
		if _, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter); err != nil {
			t.Fatal(err)
		}
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "cache.promote.duration" {
				continue
			}
			h, ok := m.Data.(metricdata.Histogram[float64])
			if !ok || len(h.DataPoints) != 1 {
				t.Fatalf("promote.duration = %#v, want one histogram point", m.Data)
			}
			if h.DataPoints[0].Count != 1 {
				t.Fatalf("promotions recorded = %d, want 1", h.DataPoints[0].Count)
			}
			if eco, _ := h.DataPoints[0].Attributes.Value("ecosystem"); eco.AsString() != "npm" {
				t.Fatalf("ecosystem attribute = %q", eco.AsString())
			}
			return
		}
	}
	t.Fatal("cache.promote.duration was never recorded")
}
