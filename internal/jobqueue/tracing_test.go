package jobqueue

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/riverqueue/river/rivertype"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TestTracingMiddleware_WorkResumesInsertTrace exercises InsertMany and
// Work directly against a fake doInner (no real River/Postgres needed —
// tracingMiddleware only ever touches ctx and the JobInsertParams/JobRow
// values it's handed), asserting that a job's execution span shares the
// exact trace ID of whatever span was active when it was inserted, as a
// real child of it — not merely a link — matching the same
// producer/consumer trace-continuation shape any two OTel-instrumented
// services get for free across a real network call. See
// tracingMiddleware's own doc comment.
func TestTracingMiddleware_WorkResumesInsertTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	m := &tracingMiddleware{tracer: tp.Tracer("test")}

	// Simulate an inserting caller (e.g. an HTTP handler, or
	// cache.Gateway.populate) that has its own active span when it calls
	// Insert.
	tracer := tp.Tracer("test")
	insertCtx, callerSpan := tracer.Start(context.Background(), "triggering-caller")

	params := &rivertype.JobInsertParams{Kind: "test.kind"}
	_, err := m.InsertMany(insertCtx, []*rivertype.JobInsertParams{params}, func(ctx context.Context) ([]*rivertype.JobInsertResult, error) {
		return nil, nil
	})
	if err != nil {
		t.Fatalf("InsertMany: %v", err)
	}
	callerSpan.End()

	if len(params.Metadata) == 0 {
		t.Fatal("InsertMany did not set job Metadata")
	}

	// Now simulate River actually running the job later — a JobRow
	// carrying exactly the Metadata InsertMany produced, on a fresh ctx
	// with no span of its own (as River's own job-execution ctx has), the
	// caller's own span long since ended.
	job := &rivertype.JobRow{ID: 42, Kind: "test.kind", Attempt: 1, Metadata: params.Metadata}
	workErr := m.Work(context.Background(), job, func(ctx context.Context) error {
		return nil
	})
	if workErr != nil {
		t.Fatalf("Work: %v", workErr)
	}

	var insertSpan, workSpan sdktrace.ReadOnlySpan
	for _, s := range recorder.Ended() {
		switch s.Name() {
		case "jobqueue.insert":
			insertSpan = s
		case "jobqueue.work":
			workSpan = s
		}
	}
	if insertSpan == nil {
		t.Fatal("no jobqueue.insert span recorded")
	}
	if workSpan == nil {
		t.Fatal("no jobqueue.work span recorded")
	}

	if workSpan.SpanContext().TraceID() != insertSpan.SpanContext().TraceID() {
		t.Errorf("jobqueue.work trace ID = %s, want insert span's trace ID %s (single trace end-to-end)", workSpan.SpanContext().TraceID(), insertSpan.SpanContext().TraceID())
	}
	if workSpan.Parent().SpanID() != insertSpan.SpanContext().SpanID() {
		t.Errorf("jobqueue.work parent span ID = %s, want insert span %s (real child, not just a link)", workSpan.Parent().SpanID(), insertSpan.SpanContext().SpanID())
	}
	if len(workSpan.Links()) != 0 {
		t.Errorf("jobqueue.work has %d links, want 0 — trace continuation should use a real parent, not a link", len(workSpan.Links()))
	}
}

// TestTracingMiddleware_InsertManyPreservesExistingMetadata confirms
// InsertMany merges the trace carrier into a job's Metadata rather than
// clobbering whatever a job kind's own InsertOpts.Metadata already set.
func TestTracingMiddleware_InsertManyPreservesExistingMetadata(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	m := &tracingMiddleware{tracer: tp.Tracer("test")}

	tracer := tp.Tracer("test")
	ctx, span := tracer.Start(context.Background(), "caller")
	defer span.End()

	params := &rivertype.JobInsertParams{
		Kind:     "test.kind",
		Metadata: []byte(`{"custom_key":"custom_value"}`),
	}
	if _, err := m.InsertMany(ctx, []*rivertype.JobInsertParams{params}, func(ctx context.Context) ([]*rivertype.JobInsertResult, error) {
		return nil, nil
	}); err != nil {
		t.Fatalf("InsertMany: %v", err)
	}

	var merged map[string]json.RawMessage
	if err := json.Unmarshal(params.Metadata, &merged); err != nil {
		t.Fatalf("unmarshal merged metadata: %v", err)
	}
	if string(merged["custom_key"]) != `"custom_value"` {
		t.Errorf("custom_key = %s, want %q", merged["custom_key"], "custom_value")
	}
	if _, ok := merged[traceCarrierKey]; !ok {
		t.Errorf("merged metadata missing %q key: %s", traceCarrierKey, params.Metadata)
	}
}

// TestTracingMiddleware_WorkWithoutCarrierIsRootSpan confirms a job with
// no trace carrier in Metadata (inserted by hand, or with tracing
// disabled at insert time) still gets a normal root span, never an
// error.
func TestTracingMiddleware_WorkWithoutCarrierIsRootSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	m := &tracingMiddleware{tracer: tp.Tracer("test")}

	job := &rivertype.JobRow{ID: 1, Kind: "test.kind", Attempt: 1}
	if err := m.Work(context.Background(), job, func(ctx context.Context) error { return nil }); err != nil {
		t.Fatalf("Work: %v", err)
	}

	ended := recorder.Ended()
	if len(ended) != 1 {
		t.Fatalf("got %d ended spans, want 1", len(ended))
	}
	if ended[0].Parent().IsValid() {
		t.Errorf("workSpan has a parent (%+v), want a root span", ended[0].Parent())
	}
}
