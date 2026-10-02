package storage

import (
	"context"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// NewInstrumentedStore wraps next with an OpenTelemetry span and an
// operation-duration histogram (label: op — a bounded 4-value set) around
// every Put/Get/Exists/Delete call, then delegates to next unchanged. If
// next also implements Presigner, the returned Store does too (each
// PresignGet/PresignPut call spanned the same way) — the standard
// optional-interface-passthrough idiom, so a storage/s3-backed deployment
// keeps exposing Presigner exactly as before and a backend with no
// meaningful notion of a signed URL correctly doesn't. See
// the architecture doc. Stater passes through the same way.
//
// tp/mp are never nil in practice — cmd/kurra always passes
// internal/observability.Providers's fields, which are genuine no-ops when
// tracing/metrics are disabled, so every call here is unconditional and
// free in that case.
func NewInstrumentedStore(next Store, tp trace.TracerProvider, mp metric.MeterProvider) Store {
	s := &instrumentedStore{
		next:   next,
		tracer: tp.Tracer("kurra/storage"),
	}
	opDuration, err := mp.Meter("kurra/storage").Float64Histogram(
		"storage.operation.duration",
		metric.WithDescription("Duration of a blob storage operation"),
		metric.WithUnit("s"),
	)
	if err == nil {
		s.opDuration = opDuration
	}

	presigner, isPresigner := next.(Presigner)
	stater, isStater := next.(Stater)
	var inner Store
	switch {
	case isPresigner && isStater:
		inner = &instrumentedPresignStatStore{instrumentedPresignStore: &instrumentedPresignStore{instrumentedStore: s, presigner: presigner}, stater: stater}
	case isPresigner:
		inner = &instrumentedPresignStore{instrumentedStore: s, presigner: presigner}
	case isStater:
		inner = &instrumentedStatStore{instrumentedStore: s, stater: stater}
	default:
		inner = s
	}
	prefixer, isPrefixer := next.(PrefixStore)
	if !isPrefixer {
		return inner
	}
	// PrefixStore is layered on last, over whichever of the above applies,
	// so the optional interfaces compose without a type per combination.
	return prefixed(inner, &prefixOps{s: s, next: prefixer})
}

type instrumentedStore struct {
	next       Store
	tracer     trace.Tracer
	opDuration metric.Float64Histogram
}

func (s *instrumentedStore) record(ctx context.Context, op, key string, start time.Time, span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
	if s.opDuration != nil {
		s.opDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("op", op)))
	}
	_ = key // reserved: key is on the span, deliberately not a metric label — see storage.<op> span attributes below
}

func (s *instrumentedStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.put", trace.WithAttributes(attribute.String("key", key)))
	n, err := s.next.Put(ctx, key, r)
	s.record(ctx, "put", key, start, span, err)
	return n, err
}

func (s *instrumentedStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.get", trace.WithAttributes(attribute.String("key", key)))
	rc, err := s.next.Get(ctx, key)
	s.record(ctx, "get", key, start, span, err)
	return rc, err
}

func (s *instrumentedStore) Exists(ctx context.Context, key string) (bool, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.exists", trace.WithAttributes(attribute.String("key", key)))
	ok, err := s.next.Exists(ctx, key)
	s.record(ctx, "exists", key, start, span, err)
	return ok, err
}

func (s *instrumentedStore) Delete(ctx context.Context, key string) error {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.delete", trace.WithAttributes(attribute.String("key", key)))
	err := s.next.Delete(ctx, key)
	s.record(ctx, "delete", key, start, span, err)
	return err
}

// instrumentedPresignStore is instrumentedStore plus a spanned Presigner
// passthrough — see NewInstrumentedStore's doc.
type instrumentedPresignStore struct {
	*instrumentedStore
	presigner Presigner
}

func (s *instrumentedPresignStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.presign_get", trace.WithAttributes(attribute.String("key", key)))
	url, err := s.presigner.PresignGet(ctx, key, ttl)
	s.record(ctx, "presign_get", key, start, span, err)
	return url, err
}

func (s *instrumentedPresignStore) PresignPut(ctx context.Context, key string, ttl time.Duration, sha256Hex string) (string, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.presign_put", trace.WithAttributes(attribute.String("key", key)))
	url, err := s.presigner.PresignPut(ctx, key, ttl, sha256Hex)
	s.record(ctx, "presign_put", key, start, span, err)
	return url, err
}

// stat spans one Stater call.
func (s *instrumentedStore) stat(ctx context.Context, st Stater, key string) (ObjectInfo, error) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, "storage.stat", trace.WithAttributes(attribute.String("key", key)))
	info, err := st.Stat(ctx, key)
	s.record(ctx, "stat", key, start, span, err)
	return info, err
}

// instrumentedStatStore is instrumentedStore plus a spanned Stater passthrough.
type instrumentedStatStore struct {
	*instrumentedStore
	stater Stater
}

func (s *instrumentedStatStore) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	return s.stat(ctx, s.stater, key)
}

// instrumentedPresignStatStore passes through both Presigner and Stater.
type instrumentedPresignStatStore struct {
	*instrumentedPresignStore
	stater Stater
}

func (s *instrumentedPresignStatStore) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	return s.stat(ctx, s.stater, key)
}

// prefixOps spans PrefixStore calls; the prefixed combination types embed
// it.
type prefixOps struct {
	s    *instrumentedStore
	next PrefixStore
}

func (p *prefixOps) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	start := time.Now()
	ctx, span := p.s.tracer.Start(ctx, "storage.list_prefix", trace.WithAttributes(attribute.String("prefix", prefix)))
	page, err := p.next.ListPrefix(ctx, prefix, cursor, limit)
	p.s.record(ctx, "list_prefix", prefix, start, span, err)
	return page, err
}

func (p *prefixOps) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	start := time.Now()
	ctx, span := p.s.tracer.Start(ctx, "storage.delete_prefix", trace.WithAttributes(attribute.String("prefix", prefix)))
	n, err := p.next.DeletePrefix(ctx, prefix)
	p.s.record(ctx, "delete_prefix", prefix, start, span, err)
	return n, err
}

type (
	instrumentedPrefixStore struct {
		*instrumentedStore
		*prefixOps
	}
	instrumentedPresignPrefixStore struct {
		*instrumentedPresignStore
		*prefixOps
	}
	instrumentedStatPrefixStore struct {
		*instrumentedStatStore
		*prefixOps
	}
	instrumentedPresignStatPrefixStore struct {
		*instrumentedPresignStatStore
		*prefixOps
	}
)

// prefixed adds the PrefixStore methods to whichever instrumented variant
// inner is.
func prefixed(inner Store, ops *prefixOps) Store {
	switch v := inner.(type) {
	case *instrumentedPresignStatStore:
		return &instrumentedPresignStatPrefixStore{v, ops}
	case *instrumentedPresignStore:
		return &instrumentedPresignPrefixStore{v, ops}
	case *instrumentedStatStore:
		return &instrumentedStatPrefixStore{v, ops}
	default:
		return &instrumentedPrefixStore{inner.(*instrumentedStore), ops}
	}
}
