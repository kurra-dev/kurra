package storage

import (
	"context"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// NewInstrumentedStore wraps next with an OpenTelemetry span and an
// operation-duration histogram around every call, then delegates to next
// unchanged. The histogram's only attribute is op, a small fixed set; the key
// is on the span, never a metric attribute. A read (Get, GetRange) is timed
// until its body is closed, so its duration includes the transfer; its span
// marks when storage answered.
//
// Optional interfaces pass through exactly: the returned Store implements
// Presigner, Stater, RangeGetter and PrefixStore when next does, and only
// then, since callers feature-detect them and a backend without one is
// served differently. A Presigner counts only when PresignerOf accepts it. Copier is always implemented, answering
// ErrCopyUnsupported when nothing under the wrapper copies, which is what a
// caller does without one. UploadSweeper is always implemented too, with no
// open uploads when nothing under the wrapper has any. Committer is always
// implemented as a ConditionalCommitter, so CommitterOf finds it only when a
// Committer is under the wrapper; its pending objects time every part,
// commit and abort. Anything else (BucketChecker) is reached through Unwrap.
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

	presigner, isPresigner := PresignerOf(next)
	stater, isStater := next.(Stater)
	ranger, isRanger := next.(RangeGetter)
	prefixer, isPrefixer := next.(PrefixStore)
	p, st, r, x := &presignOps{s, presigner}, &statOps{s, stater}, &rangeOps{s, ranger}, &prefixOps{s, prefixer}

	const (
		capPresign = 1 << iota
		capStat
		capRange
		capPrefix
	)
	caps := 0
	if isPresigner {
		caps |= capPresign
	}
	if isStater {
		caps |= capStat
	}
	if isRanger {
		caps |= capRange
	}
	if isPrefixer {
		caps |= capPrefix
	}
	// One type per combination, so the wrapper has exactly next's set.
	switch caps {
	case capPresign:
		return &struct {
			*instrumentedStore
			*presignOps
		}{s, p}
	case capStat:
		return &struct {
			*instrumentedStore
			*statOps
		}{s, st}
	case capRange:
		return &struct {
			*instrumentedStore
			*rangeOps
		}{s, r}
	case capPrefix:
		return &struct {
			*instrumentedStore
			*prefixOps
		}{s, x}
	case capPresign | capStat:
		return &struct {
			*instrumentedStore
			*presignOps
			*statOps
		}{s, p, st}
	case capPresign | capRange:
		return &struct {
			*instrumentedStore
			*presignOps
			*rangeOps
		}{s, p, r}
	case capPresign | capPrefix:
		return &struct {
			*instrumentedStore
			*presignOps
			*prefixOps
		}{s, p, x}
	case capStat | capRange:
		return &struct {
			*instrumentedStore
			*statOps
			*rangeOps
		}{s, st, r}
	case capStat | capPrefix:
		return &struct {
			*instrumentedStore
			*statOps
			*prefixOps
		}{s, st, x}
	case capRange | capPrefix:
		return &struct {
			*instrumentedStore
			*rangeOps
			*prefixOps
		}{s, r, x}
	case capPresign | capStat | capRange:
		return &struct {
			*instrumentedStore
			*presignOps
			*statOps
			*rangeOps
		}{s, p, st, r}
	case capPresign | capStat | capPrefix:
		return &struct {
			*instrumentedStore
			*presignOps
			*statOps
			*prefixOps
		}{s, p, st, x}
	case capPresign | capRange | capPrefix:
		return &struct {
			*instrumentedStore
			*presignOps
			*rangeOps
			*prefixOps
		}{s, p, r, x}
	case capStat | capRange | capPrefix:
		return &struct {
			*instrumentedStore
			*statOps
			*rangeOps
			*prefixOps
		}{s, st, r, x}
	case capPresign | capStat | capRange | capPrefix:
		return &struct {
			*instrumentedStore
			*presignOps
			*statOps
			*rangeOps
			*prefixOps
		}{s, p, st, r, x}
	}
	return s
}

type instrumentedStore struct {
	next       Store
	tracer     trace.Tracer
	opDuration metric.Float64Histogram
}

func (s *instrumentedStore) start(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span, time.Time) {
	start := time.Now()
	ctx, span := s.tracer.Start(ctx, name, trace.WithAttributes(attrs...))
	return ctx, span, start
}

func (s *instrumentedStore) record(ctx context.Context, op string, start time.Time, span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
	if s.opDuration != nil {
		s.opDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("op", op)))
	}
}

// Unwrap implements Unwrapper, so optional extensions this wrapper does not
// forward are still reachable.
func (s *instrumentedStore) Unwrap() Store { return s.next }

func (s *instrumentedStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	ctx, span, start := s.start(ctx, "storage.put", attribute.String("key", key))
	n, err := s.next.Put(ctx, key, r)
	s.record(ctx, "put", start, span, err)
	return n, err
}

func (s *instrumentedStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	ctx, span, start := s.start(ctx, "storage.get", attribute.String("key", key))
	rc, err := s.next.Get(ctx, key)
	return s.timed(ctx, "get", start, span, rc, err)
}

// timed returns rc so that its span ends, and its duration is recorded, when
// it is closed. A failed open is recorded at once.
func (s *instrumentedStore) timed(ctx context.Context, op string, start time.Time, span trace.Span, rc io.ReadCloser, err error) (io.ReadCloser, error) {
	if err != nil {
		s.record(ctx, op, start, span, err)
		return rc, err
	}
	span.AddEvent("storage.response")
	tb := &timedBody{ReadCloser: rc, s: s, ctx: ctx, op: op, start: start, span: span}
	if info, ok := rc.(InfoReader); ok {
		return timedInfoBody{tb, info}, nil
	}
	return tb, nil
}

func (s *instrumentedStore) Exists(ctx context.Context, key string) (bool, error) {
	ctx, span, start := s.start(ctx, "storage.exists", attribute.String("key", key))
	ok, err := s.next.Exists(ctx, key)
	s.record(ctx, "exists", start, span, err)
	return ok, err
}

func (s *instrumentedStore) Delete(ctx context.Context, key string) error {
	ctx, span, start := s.start(ctx, "storage.delete", attribute.String("key", key))
	err := s.next.Delete(ctx, key)
	s.record(ctx, "delete", start, span, err)
	return err
}

// ListIncompleteUploads implements UploadSweeper with the first UploadSweeper
// under the wrapper; without one there is nothing open to list.
func (s *instrumentedStore) ListIncompleteUploads(ctx context.Context, prefix, cursor string, olderThan time.Time) (UploadPage, error) {
	u, ok := UploadSweeperOf(s.next)
	if !ok {
		if prefix == "" {
			return UploadPage{}, ErrEmptyPrefix
		}
		return UploadPage{}, nil
	}
	ctx, span, start := s.start(ctx, "storage.list_uploads", attribute.String("prefix", prefix))
	page, err := u.ListIncompleteUploads(ctx, prefix, cursor, olderThan)
	s.record(ctx, "list_uploads", start, span, err)
	return page, err
}

// AbortUpload implements UploadSweeper with the first UploadSweeper under the
// wrapper; without one there is no upload to abort.
func (s *instrumentedStore) AbortUpload(ctx context.Context, key, uploadID string) error {
	u, ok := UploadSweeperOf(s.next)
	if !ok {
		return nil
	}
	ctx, span, start := s.start(ctx, "storage.abort_upload", attribute.String("key", key))
	err := u.AbortUpload(ctx, key, uploadID)
	s.record(ctx, "abort_upload", start, span, err)
	return err
}

// Copy implements Copier with the first Copier under the wrapper.
func (s *instrumentedStore) Copy(ctx context.Context, src, dst string) error {
	c, ok := copierOf(s.next)
	if !ok {
		return ErrCopyUnsupported
	}
	ctx, span, start := s.start(ctx, "storage.copy", attribute.String("key", dst), attribute.String("source", src))
	err := c.Copy(ctx, src, dst)
	s.record(ctx, "copy", start, span, err)
	return err
}

var errNoCommitter = errors.New("storage: no Committer under the instrumented store")

// Begin implements Committer with the first Committer under the wrapper.
func (s *instrumentedStore) Begin(ctx context.Context, key string, size int64) (PendingObject, error) {
	c, ok := CommitterOf(s.next)
	if !ok {
		return nil, errNoCommitter
	}
	p, err := c.Begin(ctx, key, size)
	if err != nil {
		return nil, err
	}
	return &timedPending{next: p, s: s, key: key}, nil
}

// CanCommit implements ConditionalCommitter.
func (s *instrumentedStore) CanCommit() bool {
	_, ok := CommitterOf(s.next)
	return ok
}

// timedPending records every call of the pending object under it.
type timedPending struct {
	next PendingObject
	s    *instrumentedStore
	key  string
}

func (p *timedPending) PartSize() int64 { return p.next.PartSize() }

func (p *timedPending) Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error {
	ctx, span, start := p.s.start(ctx, "storage.part", attribute.String("key", p.key), attribute.Int("part", n), attribute.Int64("size", size))
	err := p.next.Part(ctx, n, r, size)
	p.s.record(ctx, "part", start, span, err)
	return err
}

func (p *timedPending) Commit(ctx context.Context, parts int) (ObjectInfo, error) {
	ctx, span, start := p.s.start(ctx, "storage.commit", attribute.String("key", p.key), attribute.Int("parts", parts))
	info, err := p.next.Commit(ctx, parts)
	p.s.record(ctx, "commit", start, span, err)
	return info, err
}

func (p *timedPending) Abort(ctx context.Context) error {
	ctx, span, start := p.s.start(ctx, "storage.abort", attribute.String("key", p.key))
	err := p.next.Abort(ctx)
	p.s.record(ctx, "abort", start, span, err)
	return err
}

// timedBody records its read when it is closed. A read error other than EOF
// marks the span.
type timedBody struct {
	io.ReadCloser
	s      *instrumentedStore
	ctx    context.Context
	op     string
	start  time.Time
	span   trace.Span
	err    error
	closed bool
}

func (b *timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && b.err == nil {
		b.err = err
	}
	return n, err
}

func (b *timedBody) Close() error {
	err := b.ReadCloser.Close()
	if !b.closed {
		b.closed = true
		b.s.record(b.ctx, b.op, b.start, b.span, b.err)
	}
	return err
}

// timedInfoBody is a timedBody whose store returned the object's metadata.
type timedInfoBody struct {
	*timedBody
	info InfoReader
}

func (b timedInfoBody) ObjectInfo() ObjectInfo { return b.info.ObjectInfo() }

type presignOps struct {
	s    *instrumentedStore
	next Presigner
}

func (o *presignOps) PresignGet(ctx context.Context, key string, opts PresignOptions) (Presigned, error) {
	ctx, span, start := o.s.start(ctx, "storage.presign_get", attribute.String("key", key))
	p, err := o.next.PresignGet(ctx, key, opts)
	span.SetAttributes(attribute.String("presign.host", p.Host))
	o.s.record(ctx, "presign_get", start, span, err)
	return p, err
}

type statOps struct {
	s    *instrumentedStore
	next Stater
}

func (o *statOps) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	ctx, span, start := o.s.start(ctx, "storage.stat", attribute.String("key", key))
	info, err := o.next.Stat(ctx, key)
	o.s.record(ctx, "stat", start, span, err)
	return info, err
}

type rangeOps struct {
	s    *instrumentedStore
	next RangeGetter
}

func (o *rangeOps) GetRange(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	ctx, span, start := o.s.start(ctx, "storage.get_range", attribute.String("key", key), attribute.Int64("offset", offset))
	rc, err := o.next.GetRange(ctx, key, offset)
	return o.s.timed(ctx, "get_range", start, span, rc, err)
}

type prefixOps struct {
	s    *instrumentedStore
	next PrefixStore
}

func (o *prefixOps) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	ctx, span, start := o.s.start(ctx, "storage.list_prefix", attribute.String("prefix", prefix))
	page, err := o.next.ListPrefix(ctx, prefix, cursor, limit)
	o.s.record(ctx, "list_prefix", start, span, err)
	return page, err
}

func (o *prefixOps) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	ctx, span, start := o.s.start(ctx, "storage.delete_prefix", attribute.String("prefix", prefix))
	n, err := o.next.DeletePrefix(ctx, prefix)
	o.s.record(ctx, "delete_prefix", start, span, err)
	return n, err
}
