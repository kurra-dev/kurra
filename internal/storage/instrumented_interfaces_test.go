package storage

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
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// fullFake implements every optional interface a caller feature-detects, so a
// struct embedding a subset of them has exactly that subset.
type fullFake struct {
	*fakeStore
	copies int
}

func newFullFake() *fullFake { return &fullFake{fakeStore: newFakeStore()} }

func (f *fullFake) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := f.fakeStore.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	return InfoBody{ReadCloser: rc, Info: ObjectInfo{Size: int64(len(f.data[key])), ETag: `"e"`}}, nil
}

func (f *fullFake) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	v, ok := f.data[key]
	if !ok {
		return nil, ErrNotFound
	}
	return InfoBody{ReadCloser: io.NopCloser(bytes.NewBufferString(v[offset:])), Info: ObjectInfo{Size: int64(len(v))}}, nil
}

func (f *fullFake) PresignGet(context.Context, string, PresignOptions) (Presigned, error) {
	return Presigned{URL: "https://example.com/x", Host: "example.com"}, nil
}

func (f *fullFake) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	return statFake{f.fakeStore}.Stat(ctx, key)
}

func (f *fullFake) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	return prefixFake{f.fakeStore, f.data}.ListPrefix(ctx, prefix, cursor, limit)
}

func (f *fullFake) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	return prefixFake{f.fakeStore, f.data}.DeletePrefix(ctx, prefix)
}

func (f *fullFake) Copy(_ context.Context, src, dst string) error {
	v, ok := f.data[src]
	if !ok {
		return ErrNotFound
	}
	f.copies++
	f.data[dst] = v
	return nil
}

func (f *fullFake) BucketExists(context.Context) error { return nil }

type capabilities struct{ presign, stat, ranged, prefix bool }

func capabilitiesOf(s Store) capabilities {
	_, p := s.(Presigner)
	_, st := s.(Stater)
	_, r := s.(RangeGetter)
	_, x := s.(PrefixStore)
	return capabilities{p, st, r, x}
}

// The wrapper implements exactly the optional interfaces the store under it
// does, for every combination, and each passes its calls through.
func TestNewInstrumentedStore_KeepsExactlyTheOptionalInterfaces(t *testing.T) {
	tp, mp := noopProviders()
	ctx := context.Background()
	f := newFullFake()
	for _, next := range []Store{
		struct{ Store }{f},
		struct {
			Store
			Presigner
		}{f, f},
		struct {
			Store
			Stater
		}{f, f},
		struct {
			Store
			RangeGetter
		}{f, f},
		struct {
			Store
			PrefixStore
		}{f, f},
		struct {
			Store
			Presigner
			Stater
		}{f, f, f},
		struct {
			Store
			Presigner
			RangeGetter
		}{f, f, f},
		struct {
			Store
			Presigner
			PrefixStore
		}{f, f, f},
		struct {
			Store
			Stater
			RangeGetter
		}{f, f, f},
		struct {
			Store
			Stater
			PrefixStore
		}{f, f, f},
		struct {
			Store
			RangeGetter
			PrefixStore
		}{f, f, f},
		struct {
			Store
			Presigner
			Stater
			RangeGetter
		}{f, f, f, f},
		struct {
			Store
			Presigner
			Stater
			PrefixStore
		}{f, f, f, f},
		struct {
			Store
			Presigner
			RangeGetter
			PrefixStore
		}{f, f, f, f},
		struct {
			Store
			Stater
			RangeGetter
			PrefixStore
		}{f, f, f, f},
		f,
	} {
		want := capabilitiesOf(next)
		t.Run("", func(t *testing.T) {
			s := NewInstrumentedStore(next, tp, mp)
			if got := capabilitiesOf(s); got != want {
				t.Fatalf("wrapper has %+v, store under it %+v", got, want)
			}
			if _, err := s.Put(ctx, "dir/k", bytes.NewBufferString("hello")); err != nil {
				t.Fatal(err)
			}
			if p, ok := s.(Presigner); ok {
				if got, err := p.PresignGet(ctx, "dir/k", PresignOptions{}); err != nil || got.Host != "example.com" {
					t.Fatalf("PresignGet = %+v, %v", got, err)
				}
			}
			if st, ok := s.(Stater); ok {
				if _, err := st.Stat(ctx, "dir/k"); err != nil {
					t.Fatalf("Stat: %v", err)
				}
			}
			if r, ok := s.(RangeGetter); ok {
				rc, err := r.GetRange(ctx, "dir/k", 2)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(rc)
				info, hasInfo := InfoOf(rc)
				_ = rc.Close()
				if string(b) != "llo" || !hasInfo || info.Size != 5 {
					t.Fatalf("GetRange read %q, info %+v %v", b, info, hasInfo)
				}
			}
			if x, ok := s.(PrefixStore); ok {
				if page, err := x.ListPrefix(ctx, "dir/", "", 10); err != nil || len(page.Objects) != 1 {
					t.Fatalf("ListPrefix = %+v, %v", page, err)
				}
			}
		})
	}
}

// A body keeps the metadata its store returned with it.
func TestNewInstrumentedStore_GetKeepsTheBodysMetadata(t *testing.T) {
	tp, mp := noopProviders()
	ctx := context.Background()
	s := NewInstrumentedStore(newFullFake(), tp, mp)
	if _, err := s.Put(ctx, "k", bytes.NewBufferString("hello")); err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if info, ok := InfoOf(rc); !ok || info.Size != 5 || info.ETag != `"e"` {
		t.Fatalf("InfoOf = %+v, %v", info, ok)
	}

	plain := NewInstrumentedStore(newFakeStore(), tp, mp)
	if _, err := plain.Put(ctx, "k", bytes.NewBufferString("hello")); err != nil {
		t.Fatal(err)
	}
	rc2, err := plain.Get(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc2.Close() }()
	if _, ok := InfoOf(rc2); ok {
		t.Fatal("a body that came with no metadata must not claim any")
	}
}

// Copy reaches the store's server-side copy; without one it is unsupported,
// which Promote answers by reading and writing.
func TestNewInstrumentedStore_Copy(t *testing.T) {
	tp, mp := noopProviders()
	ctx := context.Background()

	f := newFullFake()
	s := NewInstrumentedStore(f, tp, mp)
	if _, err := s.Put(ctx, "src", bytes.NewBufferString("x")); err != nil {
		t.Fatal(err)
	}
	if err := Promote(ctx, s, "src", "dst"); err != nil {
		t.Fatal(err)
	}
	if f.copies != 1 || f.data["dst"] != "x" {
		t.Fatalf("copies %d, dst %q: want one server-side copy", f.copies, f.data["dst"])
	}

	plain := newFakeStore()
	ps := NewInstrumentedStore(plain, tp, mp)
	if err := ps.(Copier).Copy(ctx, "a", "b"); !errors.Is(err, ErrCopyUnsupported) {
		t.Fatalf("Copy without a copier = %v, want ErrCopyUnsupported", err)
	}
	if _, err := ps.Put(ctx, "src", bytes.NewBufferString("y")); err != nil {
		t.Fatal(err)
	}
	if err := Promote(ctx, ps, "src", "dst"); err != nil || plain.data["dst"] != "y" {
		t.Fatalf("Promote without a copier: %v, dst %q", err, plain.data["dst"])
	}
	if _, ok := ps.(Unwrapper); !ok {
		t.Fatal("the wrapper must stay unwrappable")
	}
}

// A read is timed until its body is closed, and the duration metric carries
// only the operation, never a key.
func TestNewInstrumentedStore_TimesAReadToClose(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	ctx := context.Background()

	s := NewInstrumentedStore(newFullFake(), tp, mp)
	if _, err := s.Put(ctx, "tenant/secret-name", bytes.NewBufferString("hello")); err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(ctx, "tenant/secret-name")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(spans.Ended()); n != 1 {
		t.Fatalf("%d spans ended before the body was closed, want only the put", n)
	}
	_, _ = io.ReadAll(rc)
	_ = rc.Close()
	_ = rc.Close()
	ended := spans.Ended()
	if len(ended) != 2 || ended[1].Name() != "storage.get" {
		t.Fatalf("spans %d, want the get ended once on close", len(ended))
	}
	if _, err := s.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(missing) = %v", err)
	}
	if len(spans.Ended()) != 3 {
		t.Fatal("a failed read must end its span at once")
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	ops := map[string]uint64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			h, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("%s is a %T", m.Name, m.Data)
			}
			for _, dp := range h.DataPoints {
				if dp.Attributes.Len() != 1 {
					t.Fatalf("attributes %v, want only op", dp.Attributes.ToSlice())
				}
				op, _ := dp.Attributes.Value(attribute.Key("op"))
				ops[op.AsString()] += dp.Count
			}
		}
	}
	if ops["put"] != 1 || ops["get"] != 2 {
		t.Fatalf("recorded %v, want one put and two gets", ops)
	}
}
