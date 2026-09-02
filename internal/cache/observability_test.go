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
	"github.com/kurra-dev/kurra/internal/storage/localfs"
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
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	defer func() { _ = mp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithObservability(tp, mp))
	principal := auth.Principal{TenantID: "t1", ProjectID: "p1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	// Miss, then hit.
	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
		t.Fatalf("Fetch (miss): %v", err)
	}
	if _, _, err := gw.Fetch(context.Background(), principal, art); err != nil {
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

func TestGateway_PopulateSpanLinksTriggeringCaller(t *testing.T) {
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store, WithObservability(tp, sdkmetric.NewMeterProvider()))
	principal := auth.Principal{TenantID: "t1", ProjectID: "p1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	// The triggering request runs inside its own span, exactly like a real
	// HTTP request would (see internal/api's TracingMiddleware) — populate
	// should link back to it, not nest under it (see populate's doc
	// comment).
	tracer := tp.Tracer("test")
	ctx, callerSpan := tracer.Start(context.Background(), "test-request")
	if _, _, err := gw.Fetch(ctx, principal, art); err != nil {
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
	links := populateSpan.Links()
	if len(links) != 1 {
		t.Fatalf("cache.populate span has %d links, want 1", len(links))
	}
	if links[0].SpanContext.TraceID() != callerSpan.SpanContext().TraceID() {
		t.Errorf("link trace ID = %s, want caller's %s", links[0].SpanContext.TraceID(), callerSpan.SpanContext().TraceID())
	}
	if links[0].SpanContext.SpanID() != callerSpan.SpanContext().SpanID() {
		t.Errorf("link span ID = %s, want caller's %s", links[0].SpanContext.SpanID(), callerSpan.SpanContext().SpanID())
	}
	// populate is its own trace root, not a child of the caller's trace.
	if populateSpan.SpanContext().TraceID() == callerSpan.SpanContext().TraceID() {
		t.Error("cache.populate span shares the caller's trace ID — expected an independently-rooted trace")
	}
}
