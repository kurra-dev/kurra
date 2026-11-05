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

	gw := New(storagetest.Shared{Store: store}, WithObservability(tp, mp))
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

// The fair-queuing gauges and counters are read at scrape: a held slot shows
// as executing on the artifact dispatcher, a refusal under its reason, and no
// token wait begun with a slot held.
func TestGateway_RecordsFairQueueMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()
	gw := New(storagetest.Shared{Store: memstore.New()}, WithObservability(sdktrace.NewTracerProvider(), mp), WithUpstreamInflight(1, 0))
	held := newHeldAdapter()
	close(held.release)
	p := auth.Principal{TenantID: "a"}
	rc, err := gw.fetchUpstream(context.Background(), p, coldArt("x"), held, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), held, nil); !isBusy(err) {
		t.Fatalf("err = %v, want ErrUpstreamBusy", err)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	// A tenant's gauge is left out while it is 0.
	gauge := func(name, dispatcher, tenant string) int64 {
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if g, ok := m.Data.(metricdata.Gauge[int64]); ok && m.Name == name {
					for _, dp := range g.DataPoints {
						d, _ := attrString(dp, "dispatcher")
						tn, _ := attrString(dp, "tenant_id")
						if d == dispatcher && tn == tenant {
							return dp.Value
						}
					}
				}
			}
		}
		return 0
	}
	if n := gauge("cache.upstream_fq.executing", "artifact", "a"); n != 1 {
		t.Errorf("tenant a's artifact executing = %d, want 1", n)
	}
	if n := gauge("cache.upstream_fq.executing", "metadata", "a"); n != 0 {
		t.Errorf("tenant a's metadata executing = %d, want 0", n)
	}
	refused := map[string]int64{}
	for _, dp := range sumDataPoints(t, &rm, "cache.refused") {
		reason, _ := attrString(dp, "reason")
		refused[reason] += dp.Value
	}
	if refused["upstream_queue_wait"] != 1 {
		t.Errorf("refusals = %v, want one upstream_queue_wait", refused)
	}
	var waits int64
	for _, dp := range sumDataPoints(t, &rm, "cache.upstream_fq.slot_held_waiting") {
		waits += dp.Value
	}
	if waits != 0 {
		t.Errorf("token waits begun with a slot held = %d, want none", waits)
	}
	var lockWaits uint64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "cache.upstream_fq.lock_wait" {
				continue
			}
			h, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("lock_wait is %T, want a float64 histogram", m.Data)
			}
			for _, dp := range h.DataPoints {
				lockWaits += dp.Count
				if len(dp.Bounds) == 0 || dp.Bounds[0] > 1e-5 {
					t.Errorf("lock_wait bounds = %v, want sub-millisecond buckets", dp.Bounds)
				}
			}
		}
	}
	if lockWaits == 0 {
		t.Error("no lock_wait recorded")
	}
}

func TestGateway_PopulateSpanIsChildOfTriggeringCaller(t *testing.T) {
	store := memstore.New()

	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}

	gw := New(storagetest.Shared{Store: store}, WithObservability(tp, sdkmetric.NewMeterProvider()))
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

// A cold fetch commits its object once, and the fill is measured: the commit
// by kind, the fill by outcome, the request's wait, the requests per fill, and
// the spool's bytes, none held once the reader is closed.
func TestGateway_RecordsTheFill(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	gw := New(storagetest.Shared{Store: memstore.New()}, WithObservability(sdktrace.NewTracerProvider(), mp))

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	for range 2 { // a miss, then a hit: only the miss commits
		rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, art, adapter)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	metrics := map[string]metricdata.Aggregation{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metrics[m.Name] = m.Data
		}
	}
	onePoint := func(name, attr, want string) {
		t.Helper()
		var count uint64
		var attrs attribute.Set
		switch h := metrics[name].(type) {
		case metricdata.Histogram[float64]:
			if len(h.DataPoints) != 1 {
				t.Fatalf("%s = %#v, want one point", name, h)
			}
			count, attrs = h.DataPoints[0].Count, h.DataPoints[0].Attributes
		case metricdata.Histogram[int64]:
			if len(h.DataPoints) != 1 {
				t.Fatalf("%s = %#v, want one point", name, h)
			}
			count, attrs = h.DataPoints[0].Count, h.DataPoints[0].Attributes
		default:
			t.Fatalf("%s = %#v, want a histogram", name, metrics[name])
		}
		if count != 1 {
			t.Fatalf("%s recorded %d times, want 1", name, count)
		}
		if attr != "" {
			if v, _ := attrs.Value(attribute.Key(attr)); v.AsString() != want {
				t.Fatalf("%s %s = %q, want %q", name, attr, v.AsString(), want)
			}
		}
	}
	onePoint("cache.commit.duration", "kind", "put")
	onePoint("cache.commit.duration", "ecosystem", "npm")
	onePoint("cache.fill.duration", "outcome", "stored")
	onePoint("cache.fill.wait", "outcome", "stored")
	onePoint("cache.fill.subscribers", "", "")

	active, ok := metrics["cache.fill.active"].(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("cache.fill.active = %#v", metrics["cache.fill.active"])
	}
	for _, p := range active.DataPoints {
		if p.Value != 0 {
			state, _ := p.Attributes.Value("state")
			t.Fatalf("%d fills still %s after the fill ended", p.Value, state.AsString())
		}
	}
	spool, ok := metrics["cache.spool.bytes"].(metricdata.Gauge[int64])
	if !ok || len(spool.DataPoints) != 2 {
		t.Fatalf("cache.spool.bytes = %#v, want a filling and a serving point", metrics["cache.spool.bytes"])
	}
	for _, p := range spool.DataPoints {
		if p.Value != 0 {
			t.Fatalf("spool bytes = %d after the reader closed", p.Value)
		}
	}
}
