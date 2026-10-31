package storage_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// The instrumented wrapper is a Committer exactly when the store under it is,
// and times every call of its pending objects.
func TestNewInstrumentedStore_Committer(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	ctx := context.Background()

	mem := memstore.New()
	s := storage.NewInstrumentedStore(mem, tracenoop.NewTracerProvider(), mp)
	c, ok := storage.CommitterOf(s)
	if !ok {
		t.Fatal("the wrapper over a Committer must be found as one")
	}
	if _, wrapped := c.(storage.Unwrapper); !wrapped {
		t.Fatalf("CommitterOf found %T, want the wrapper so its calls are timed", c)
	}
	p, err := c.Begin(ctx, "k", 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Part(ctx, 1, bytes.NewReader([]byte("hello")), 5); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Exists(ctx, "k"); ok {
		t.Fatal("readable before Commit")
	}
	info, err := p.Commit(ctx, 1)
	if err != nil || info.Size != 5 {
		t.Fatalf("Commit = %+v, %v", info, err)
	}
	if err := p.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	ops := map[string]uint64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			for _, dp := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				op, _ := dp.Attributes.Value(attribute.Key("op"))
				ops[op.AsString()] += dp.Count
			}
		}
	}
	if ops["part"] != 1 || ops["commit"] != 1 || ops["abort"] != 1 {
		t.Fatalf("recorded %v, want one part, commit and abort", ops)
	}

	bare := storage.NewInstrumentedStore(plainStore{mem}, tracenoop.NewTracerProvider(), mp)
	if _, ok := storage.CommitterOf(bare); ok {
		t.Fatal("the wrapper over a store that does not commit must not be found as a Committer")
	}
	if _, err := bare.(storage.Committer).Begin(ctx, "k", 1); err == nil {
		t.Fatal("Begin with nothing to commit with must fail")
	}
}

// unwrapping wraps a store without forwarding anything.
type unwrapping struct{ storage.Store }

func (u unwrapping) Unwrap() storage.Store { return u.Store }

func TestCommitterOf_FollowsUnwrap(t *testing.T) {
	if _, ok := storage.CommitterOf(unwrapping{memstore.New()}); !ok {
		t.Fatal("a Committer under an Unwrapper must be found")
	}
	if _, ok := storage.CommitterOf(plainStore{memstore.New()}); ok {
		t.Fatal("a store that hides its Committer is not one")
	}
}

func TestCheckParts(t *testing.T) {
	const ps = 10
	for _, c := range []struct {
		name  string
		sizes map[int]int64
		parts int
		total int64
		ok    bool
	}{
		{"none", nil, 0, 0, true},
		{"one short part", map[int]int64{1: 3}, 1, 3, true},
		{"full parts then a short one", map[int]int64{1: ps, 2: ps, 3: 1}, 3, 21, true},
		{"later parts ignored", map[int]int64{1: ps, 2: 4, 3: ps}, 2, 14, true},
		{"a missing part", map[int]int64{1: ps, 3: 1}, 3, 0, false},
		{"a short part before the last", map[int]int64{1: 4, 2: 1}, 2, 0, false},
		{"too many parts", nil, storage.MaxParts + 1, 0, false},
	} {
		total, err := storage.CheckParts(c.sizes, c.parts, ps)
		if c.ok != (err == nil) || total != c.total {
			t.Errorf("%s: %d, %v", c.name, total, err)
		}
		if err != nil && !errors.Is(err, storage.ErrInvalidPart) {
			t.Errorf("%s: %v is not ErrInvalidPart", c.name, err)
		}
	}
}

func TestPartSizeFor(t *testing.T) {
	const base = 16 << 20
	for _, c := range []struct{ size, want int64 }{
		{-1, base},
		{0, base},
		{base * storage.MaxParts, base},
		{base*storage.MaxParts + 1, base + 1},
	} {
		if got := storage.PartSizeFor(c.size, base); got != c.want {
			t.Errorf("PartSizeFor(%d) = %d, want %d", c.size, got, c.want)
		}
	}
}
