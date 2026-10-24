package kev

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// fakeStore records what the worker asks of it.
type fakeStore struct {
	applyResult ApplyResult
	applyErr    error
	applied     []Feed

	attempts   int
	failures   []string
	failureCtx []error // the context error seen by each RecordFailure
	state      State
}

func (f *fakeStore) Lookup(context.Context, []string) (map[string]Entry, error) { return nil, nil }
func (f *fakeStore) GetState(context.Context) (State, error)                    { return f.state, nil }
func (f *fakeStore) RecordAttempt(context.Context, time.Time) error {
	f.attempts++
	return nil
}

func (f *fakeStore) RecordFailure(ctx context.Context, _ time.Time, msg string) error {
	f.failures = append(f.failures, msg)
	f.failureCtx = append(f.failureCtx, ctx.Err())
	return nil
}

func (f *fakeStore) Apply(_ context.Context, feed Feed, _ time.Time) (ApplyResult, error) {
	f.applied = append(f.applied, feed)
	return f.applyResult, f.applyErr
}

type harness struct {
	store  *fakeStore
	worker *SyncWorker
	logs   *bytes.Buffer
	reader *sdkmetric.ManualReader
}

func newHarness(t *testing.T, h http.HandlerFunc) *harness {
	t.Helper()
	store := &fakeStore{}
	logs := &bytes.Buffer{}
	reader := sdkmetric.NewManualReader()
	metrics, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), store)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{
		store: store, logs: logs, reader: reader,
		worker: &SyncWorker{
			Store: store, Client: serve(t, h), Metrics: metrics,
			Logger: slog.New(slog.NewTextHandler(logs, nil)),
			Now:    func() time.Time { return testNow },
		},
	}
}

func (h *harness) runs(t *testing.T) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := h.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "kev.sync.runs" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				result, _ := dp.Attributes.Value("result")
				out[result.AsString()] += dp.Value
			}
		}
	}
	return out
}

func ok(t *testing.T, entries ...map[string]any) http.HandlerFunc {
	body := catalogue(t, "2026-10-23T19:30:18.9209Z", len(entries), entries...)
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func isCancel(err error) bool {
	var c *rivertype.JobCancelError
	return errors.As(err, &c)
}

func TestSyncWorker_Applies(t *testing.T) {
	h := newHarness(t, ok(t, entry("CVE-2026-0001", nil), entry("CVE-2026-0002", nil)))
	h.store.applyResult = ApplyResult{Added: 2, AddedIDs: []string{"CVE-2026-0001", "CVE-2026-0002"}, Changed: 2}
	if err := h.worker.Work(context.Background(), &river.Job[SyncArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(h.store.applied) != 1 || len(h.store.applied[0].Entries) != 2 || h.store.attempts != 1 || len(h.store.failures) != 0 {
		t.Errorf("applied=%d attempts=%d failures=%v", len(h.store.applied), h.store.attempts, h.store.failures)
	}
	if got := h.runs(t); got["applied"] != 1 || len(got) != 1 {
		t.Errorf("runs = %v", got)
	}
	for _, want := range []string{"kev: sync applied", "CVE-2026-0001", "added=2"} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, h.logs)
		}
	}
}

func TestSyncWorker_OlderCatalogueIsASuccessThatSaysSo(t *testing.T) {
	h := newHarness(t, ok(t, entry("CVE-2026-0001", nil)))
	h.store.applyResult = ApplyResult{OlderCatalogue: true}
	if err := h.worker.Work(context.Background(), &river.Job[SyncArgs]{}); err != nil {
		t.Fatalf("an older catalogue must not fail the job: %v", err)
	}
	if got := h.runs(t); got["noop"] != 1 || len(got) != 1 {
		t.Errorf("runs = %v", got)
	}
	if len(h.store.failures) != 0 || !strings.Contains(h.logs.String(), "older") {
		t.Errorf("failures = %v, log:\n%s", h.store.failures, h.logs)
	}
}

func TestSyncWorker_RejectedCatalogueCancelsTheJob(t *testing.T) {
	cases := map[string]struct {
		handler func(t *testing.T) http.HandlerFunc
		applied error
	}{
		"removal cap":     {func(t *testing.T) http.HandlerFunc { return ok(t, entry("CVE-2026-0001", nil)) }, fmt.Errorf("%w: 90 absent", ErrRemovalCap)},
		"empty catalogue": {func(t *testing.T) http.HandlerFunc { return ok(t) }, nil},
		"too many skipped": {func(t *testing.T) http.HandlerFunc {
			return ok(t, entry("bad", nil), entry("bad2", nil), entry("bad3", nil), entry("bad4", nil), entry("CVE-2026-0001", nil))
		}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.handler(t))
			h.store.applyErr = tc.applied
			err := h.worker.Work(context.Background(), &river.Job[SyncArgs]{})
			if !isCancel(err) {
				t.Fatalf("err = %v, want a cancelled job (retrying would fetch the same catalogue)", err)
			}
			if len(h.store.failures) != 1 {
				t.Errorf("failures recorded = %v, want one", h.store.failures)
			}
			if got := h.runs(t); got["rejected"] != 1 || got["failed"] != 0 {
				t.Errorf("runs = %v, want rejected not failed", got)
			}
		})
	}
}

func TestSyncWorker_TransientFailureRetries(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusBadGateway) })
	err := h.worker.Work(context.Background(), &river.Job[SyncArgs]{})
	if err == nil || isCancel(err) {
		t.Fatalf("err = %v, want a plain error so River retries", err)
	}
	if got := h.runs(t); got["failed"] != 1 || got["rejected"] != 0 {
		t.Errorf("runs = %v", got)
	}
	if len(h.store.failures) != 1 || !strings.Contains(h.store.failures[0], "502") {
		t.Errorf("failures = %v", h.store.failures)
	}
	if len(h.store.applied) != 0 {
		t.Error("a failed download reached Apply")
	}
}

func TestSyncWorker_CancelledContextStillRecordsTheFailure(t *testing.T) {
	h := newHarness(t, ok(t, entry("CVE-2026-0001", nil)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.worker.Work(ctx, &river.Job[SyncArgs]{}); err == nil {
		t.Fatal("a cancelled run succeeded")
	}
	if len(h.store.failures) != 1 || h.store.failureCtx[0] != nil {
		t.Errorf("failures = %v, ctx errors = %v: the write must run on a live context", h.store.failures, h.store.failureCtx)
	}
}

func TestSyncWorker_WarnsOnACountMismatchAndOnSkippedEntries(t *testing.T) {
	body := catalogue(t, "2026-10-23T00:00:00Z", 99, entry("CVE-2026-0001", nil), entry("not-a-cve", nil))
	h := newHarness(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
	if err := h.worker.Work(context.Background(), &river.Job[SyncArgs]{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"differs from its entries", "declared=99", "failed validation", "skipped=1"} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, h.logs)
		}
	}
}

func TestSyncWorker_TimeoutIsLiftedAndBelowTheRescueWindow(t *testing.T) {
	d := (&SyncWorker{}).Timeout(nil)
	// River rescues a job running longer than 1h by default and the service
	// raises that to 8h; the Registry.Build check covers the configured value.
	if d != 5*time.Minute || d >= time.Hour {
		t.Errorf("Timeout = %s", d)
	}
}

func TestSyncArgs_UniquenessIgnoresCompletedJobs(t *testing.T) {
	states := SyncArgs{}.InsertOpts().UniqueOpts.ByState
	if len(states) == 0 {
		t.Fatal("no explicit unique states: River's default includes completed and drops a run-now")
	}
	for _, s := range states {
		if s == rivertype.JobStateCompleted || s == rivertype.JobStateCancelled || s == rivertype.JobStateDiscarded {
			t.Errorf("unique state %q would block a later insert", s)
		}
	}
	args := SyncArgs{}
	if args.Kind() != "kev.sync" || args.InsertOpts().MaxAttempts != 3 {
		t.Errorf("kind = %q, attempts = %d", args.Kind(), args.InsertOpts().MaxAttempts)
	}
}

// The names the deployment docs and alert rules use are what the service's
// Prometheus exporter (built with the "kurra" namespace, as
// internal/observability does) actually publishes.
func TestMetrics_PrometheusNames(t *testing.T) {
	registry := prometheus.NewRegistry()
	exporter, err := otelprometheus.New(otelprometheus.WithNamespace("kurra"), otelprometheus.WithRegisterer(registry))
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{state: State{LastSuccessAt: time.Now().Add(-time.Minute)}}
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter)), store)
	if err != nil {
		t.Fatal(err)
	}
	m.run(context.Background(), resultApplied)
	m.run(context.Background(), resultRejected)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range families {
		got[f.GetName()] = f.GetType().String()
	}
	for name, typ := range map[string]string{
		"kurra_kev_sync_runs_total":            "COUNTER",
		"kurra_kev_sync_seconds_since_success": "GAUGE",
	} {
		if got[name] != typ {
			t.Errorf("%s: type %q, want %s (exposed: %v)", name, got[name], typ, got)
		}
	}
	var results []string
	for _, f := range families {
		if f.GetName() != "kurra_kev_sync_runs_total" {
			continue
		}
		for _, metric := range f.GetMetric() {
			for _, l := range metric.GetLabel() {
				if l.GetName() == "result" {
					results = append(results, l.GetValue())
				}
			}
		}
	}
	slices.Sort(results)
	if !slices.Equal(results, []string{"applied", "rejected"}) {
		t.Errorf("result labels = %v", results)
	}
}

func TestMetrics_SecondsSinceSuccessObservesOnlyAfterASuccess(t *testing.T) {
	store := &fakeStore{}
	reader := sdkmetric.NewManualReader()
	if _, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), store); err != nil {
		t.Fatal(err)
	}
	gauge := func() []float64 {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatal(err)
		}
		var out []float64
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name == "kev.sync.seconds_since_success" {
					for _, dp := range m.Data.(metricdata.Gauge[float64]).DataPoints {
						out = append(out, dp.Value)
					}
				}
			}
		}
		return out
	}
	if got := gauge(); len(got) != 0 {
		t.Errorf("gauge observed %v before any success", got)
	}
	store.state.LastSuccessAt = time.Now().Add(-90 * time.Second)
	if got := gauge(); len(got) != 1 || got[0] < 85 || got[0] > 120 {
		t.Errorf("gauge = %v, want about 90", got)
	}
}
