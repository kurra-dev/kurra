package jobqueue

import (
	"context"
	"encoding/json"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// traceContextPropagator does the actual Inject/Extract through a job's
// Metadata. A package-level, hardcoded propagation.TraceContext{} rather
// than otel.GetTextMapPropagator() — this package's own correctness
// can't depend on some other package (internal/observability.Setup)
// having already run and called otel.SetTextMapPropagator; that's
// exactly the kind of implicit global-state coupling that breaks quietly
// in a test, or if init order ever changes. internal/observability.Setup
// sets that same global to propagation.TraceContext{} too, so this
// matches production behavior — it just doesn't depend on it.
var traceContextPropagator = propagation.TraceContext{}

// traceCarrierKey is the JSON key tracingMiddleware stores an injected
// W3C trace context under inside a job's own Metadata blob (InsertOpts.
// Metadata / rivertype.JobRow.Metadata) — namespaced so it can never
// collide with a job kind's own use of Metadata for its own bookkeeping.
const traceCarrierKey = "kurra_trace"

// tracingMiddleware wraps every job insert and every job execution with
// an OpenTelemetry span, generic across every job kind registered
// anywhere in this codebase — see this package's own doc comment on why
// it stays kind-agnostic.
//
// A River job can run seconds, hours, or (after a retry/snooze) days
// after it was inserted, quite possibly in a different process than the
// one that inserted it — River's job queue is fully DB-mediated, and
// more than one client/worker process against the same database is the
// normal deployment shape (see jobqueue.New's doc). InsertMany injects
// the inserting span's W3C trace context into the job's own Metadata
// (the only thing this package controls the shape of that survives the
// insert→execution gap, both across process boundaries and across
// however long the job sits queued), and Work extracts it back out and
// resumes it as a *real remote parent* — same trace ID as whatever
// inserted the job, not a separate trace merely linked to it. This is
// the standard OTel pattern for message-queue producer/consumer spans
// (an HTTP client and server round a network call the same way, via
// trace.ContextWithRemoteSpanContext / otelgin's own incoming-header
// extraction) — a consumer span becomes a genuine child of the producer
// span it was enqueued under, however much later it actually runs. A job
// with no carrier in Metadata (inserted by hand, or by a process
// predating this middleware) just gets a normal root span instead of an
// error. See the architecture doc.
type tracingMiddleware struct {
	river.MiddlewareDefaults
	tracer trace.Tracer
}

var (
	_ rivertype.JobInsertMiddleware = (*tracingMiddleware)(nil)
	_ rivertype.WorkerMiddleware    = (*tracingMiddleware)(nil)
)

// metadataCarrier adapts a flat map[string]string to
// propagation.TextMapCarrier, the same shape an HTTP header map already
// satisfies, so the standard W3C trace-context propagator can Inject/
// Extract through a job's Metadata exactly like it does through request
// headers elsewhere in this codebase (otelgin.Middleware).
type metadataCarrier map[string]string

func (c metadataCarrier) Get(key string) string { return c[key] }
func (c metadataCarrier) Set(key, value string) { c[key] = value }
func (c metadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// InsertMany starts one span around the batch insert doInner performs,
// then — if that span is part of a real trace, i.e. tracing is enabled
// and this insert happened inside some caller's own span — injects its
// context into every job's Metadata before doInner runs, so
// tracingMiddleware.Work can later resume this exact trace, regardless
// of which process ends up running the job. Every caller in this
// codebase today inserts one job, or several jobs of the same kind, per
// call (see e.g. enterprise/osvingest's DeltaSyncCoordinatorWorker
// fanning DeltaSyncArgs out one Insert at a time) — manyParams[0].Kind is
// a representative, not necessarily exhaustive, name for the span.
func (m *tracingMiddleware) InsertMany(ctx context.Context, manyParams []*rivertype.JobInsertParams, doInner func(context.Context) ([]*rivertype.JobInsertResult, error)) ([]*rivertype.JobInsertResult, error) {
	name := "jobqueue.insert"
	var kindAttr attribute.KeyValue
	if len(manyParams) > 0 {
		kindAttr = attribute.String("jobqueue.kind", manyParams[0].Kind)
	}

	ctx, span := m.tracer.Start(ctx, name, trace.WithAttributes(
		kindAttr,
		attribute.Int("jobqueue.batch_size", len(manyParams)),
	))
	defer span.End()

	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		carrier := metadataCarrier{}
		traceContextPropagator.Inject(ctx, carrier)
		if raw, err := json.Marshal(carrier); err == nil && len(carrier) > 0 {
			for _, params := range manyParams {
				params.Metadata = setMetadataKey(params.Metadata, traceCarrierKey, raw)
			}
		}
	}

	results, err := doInner(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return results, err
}

// Work resumes the trace that inserted this job (see this type's doc
// comment) and starts a real child span for one job execution — the
// same trace ID an operator would see in the HTTP response (or
// whichever job's own execution) that originally triggered the insert.
// A job with no carrier in Metadata resumes nothing and just gets a
// normal root span, never an error.
func (m *tracingMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	if remoteCtx, ok := extractRemoteTraceContext(job.Metadata); ok {
		ctx = trace.ContextWithRemoteSpanContext(ctx, remoteCtx)
	}

	ctx, span := m.tracer.Start(ctx, "jobqueue.work", trace.WithAttributes(
		attribute.String("jobqueue.kind", job.Kind),
		attribute.Int("jobqueue.attempt", job.Attempt),
		attribute.Int64("jobqueue.job_id", job.ID),
	))
	defer span.End()

	err := doInner(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

// extractRemoteTraceContext pulls the trace context
// tracingMiddleware.InsertMany stashed in metadata back out, if any — ok
// is false for nil/empty metadata, metadata with no carrier under
// traceCarrierKey (nothing to resume, not an error), or a carrier that
// fails to extract a valid SpanContext (e.g. tracing was disabled at
// insert time, so nothing real was ever injected).
func extractRemoteTraceContext(metadata []byte) (sc trace.SpanContext, ok bool) {
	if len(metadata) == 0 {
		return trace.SpanContext{}, false
	}
	var wrapper struct {
		TraceCarrier metadataCarrier `json:"kurra_trace"`
	}
	if err := json.Unmarshal(metadata, &wrapper); err != nil || len(wrapper.TraceCarrier) == 0 {
		return trace.SpanContext{}, false
	}
	remoteCtx := traceContextPropagator.Extract(context.Background(), wrapper.TraceCarrier)
	remoteSC := trace.SpanContextFromContext(remoteCtx)
	return remoteSC, remoteSC.IsValid()
}

// setMetadataKey returns existing (a job's Metadata JSON object, valid
// per rivertype.JobRow.Metadata's own doc, or nil/empty for a fresh
// insert) with key set to value, merging rather than clobbering whatever
// a job kind's own InsertOpts.Metadata already carries. Malformed
// existing JSON (should not happen — River and every caller in this
// codebase always write a valid object) falls back to a fresh object
// carrying just key, rather than failing the insert over an
// observability side channel.
func setMetadataKey(existing []byte, key string, value json.RawMessage) []byte {
	obj := map[string]json.RawMessage{}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &obj)
	}
	obj[key] = value
	merged, err := json.Marshal(obj)
	if err != nil {
		return existing
	}
	return merged
}
