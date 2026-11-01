package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
)

// metricsGateway is fillGateway with its metrics read by the returned reader.
func metricsGateway(t *testing.T, opts ...Option) (*Gateway, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	gw, _, _ := fillGateway(t, newCommitStore(), append(opts, WithObservability(sdktrace.NewTracerProvider(), mp))...)
	return gw, reader
}

func collect(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Aggregation {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]metricdata.Aggregation{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m.Data
		}
	}
	return out
}

// sumWhere is the value of the counter's points whose attr is want.
func sumWhere(t *testing.T, m map[string]metricdata.Aggregation, name, attr, want string) int64 {
	t.Helper()
	sum, ok := m[name].(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s = %#v, want a counter", name, m[name])
	}
	var n int64
	for _, p := range sum.DataPoints {
		if v, _ := p.Attributes.Value(attribute.Key(attr)); v.AsString() == want {
			n += p.Value
		}
	}
	return n
}

// A refusal for want of room is counted by its reason, and so is each
// request answered with a remembered one.
func TestObservability_RefusalsAreCountedByReason(t *testing.T) {
	gw, reader := metricsGateway(t, WithSpoolBudget(1), WithSpoolWait(-1))
	gw.directSlots = newTenantSlots(0)
	digestOnly := &heldBodyAdapter{body: []byte("tarball-bytes")}
	art := fillArtifact
	art.ExpectedSHA256 = hexDigest(digestOnly.body)
	if r := receive(t, "a request", deliverAsync(context.Background(), gw, art, digestOnly, DeliverOptions{})); !errors.Is(r.err, ErrSpoolFull) {
		t.Fatalf("err = %v", r.err)
	}

	gw.Signatures = signature.New(nil)
	never := &sizedAttestingAdapter{sizedAdapter: sizedAdapter{body: make([]byte, 2<<20)}}
	huge := fillArtifact
	huge.Name, huge.Path = "huge", "huge-1.0.0.tgz"
	for range 3 {
		if r := receive(t, "a request", deliverAsync(context.Background(), gw, huge, never, DeliverOptions{})); !errors.Is(r.err, ErrSpoolFull) {
			t.Fatalf("err = %v", r.err)
		}
	}
	m := collect(t, reader)
	if n := sumWhere(t, m, "cache.refused", "reason", "spool_full"); n != 1 {
		t.Fatalf("spool_full refusals = %d, want 1", n)
	}
	if n := sumWhere(t, m, "cache.refused", "reason", "spool_never_fits"); n != 1 {
		t.Fatalf("spool_never_fits refusals = %d, want 1", n)
	}
	if n := sumWhere(t, m, "cache.refused", "reason", "remembered"); n != 2 {
		t.Fatalf("remembered refusals = %d, want 2", n)
	}
}

// failingBodyAdapter sends n bytes, then fails.
type failingBodyAdapter struct{ n int }

func (a failingBodyAdapter) Name() string { return "npm" }

func (a failingBodyAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(io.MultiReader(bytes.NewReader(make([]byte, a.n)), errReader{})), nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// The bytes a fill fetched and did not store are counted, as are the spool's
// writes to disk, and the gauges of the wait line and the slots are reported.
func TestObservability_DiscardsWritesAndGauges(t *testing.T) {
	gw, reader := metricsGateway(t)
	if r := receive(t, "the failed fill", deliverAsync(context.Background(), gw, fillArtifact, failingBodyAdapter{n: 100}, DeliverOptions{})); r.err == nil {
		t.Fatal("want the upstream's failure")
	}
	big := fillArtifact
	big.Name, big.Path = "big", "big-1.0.0.tgz"
	if r := receive(t, "the large fill", deliverAsync(context.Background(), gw, big, &heldBodyAdapter{body: fillOf(1 << 20)}, DeliverOptions{})); r.err != nil {
		t.Fatal(r.err)
	}

	m := collect(t, reader)
	if n := sumWhere(t, m, "cache.fill.discarded", "ecosystem", "npm"); n != 100 {
		t.Fatalf("discarded bytes = %d, want 100", n)
	}
	h, ok := m["cache.spool.write.duration"].(metricdata.Histogram[float64])
	if !ok || len(h.DataPoints) != 1 || h.DataPoints[0].Count == 0 {
		t.Fatalf("cache.spool.write.duration = %#v, want the large file's writes", m["cache.spool.write.duration"])
	}
	if g, ok := m["cache.upstream_inflight.queued"].(metricdata.Gauge[int64]); !ok || len(g.DataPoints) != 1 {
		t.Fatalf("cache.upstream_inflight.queued = %#v", m["cache.upstream_inflight.queued"])
	}
	if g, ok := m["cache.fill.slots"].(metricdata.Gauge[int64]); !ok || len(g.DataPoints) != 2 {
		t.Fatalf("cache.fill.slots = %#v, want a storage_direct and a check point", m["cache.fill.slots"])
	}
}
