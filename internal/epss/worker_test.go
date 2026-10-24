package epss

import (
	"context"
	"errors"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// memStore is an in-memory Store that applies the same gate as the real one.
type memStore struct {
	mu     sync.Mutex
	state  State
	scores map[string]Score

	applyCalls  int
	attempts    int
	noops       int
	failures    []string
	lockHeld    bool
	failBook    bool // bookkeeping writes fail, as with the database down
	lastBookCtx error
}

func newMemStore() *memStore { return &memStore{scores: map[string]Score{}} }

func (m *memStore) Apply(_ context.Context, feed Header, force bool, rows iter.Seq2[Row, error]) (ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyCalls++
	if m.lockHeld {
		return ApplyResult{Skipped: true, LockHeld: true}, nil
	}
	proceed, _ := Gate(m.state, feed.ScoreDate, force, func() (int, error) { return len(m.scores), nil })
	if !proceed {
		return ApplyResult{Skipped: true}, nil
	}
	var res ApplyResult
	staged := map[string]Score{}
	for row, err := range rows {
		if err != nil {
			return ApplyResult{}, err
		}
		res.Rows++
		staged[row.CVE] = Score{CVE: row.CVE, Probability: row.Probability, Percentile: row.Percentile, ScoreDate: feed.ScoreDate}
	}
	for k, v := range staged {
		if old, ok := m.scores[k]; !ok || old != v {
			res.Changed++
		}
		m.scores[k] = v
	}
	m.state.ScoreDate, m.state.ModelVersion, m.state.RowCount = feed.ScoreDate, feed.ModelVersion, len(staged)
	m.state.LastSuccessAt, m.state.ConsecutiveFailures, m.state.LastError = time.Now(), 0, ""
	return res, nil
}

func (m *memStore) Lookup(context.Context, []string) (map[string]Score, error) { return nil, nil }

func (m *memStore) GetState(context.Context) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, nil
}

func (m *memStore) ScoredCount(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.scores), nil
}

func (m *memStore) book(ctx context.Context) error {
	m.lastBookCtx = ctx.Err()
	if m.failBook {
		return errors.New("database is down")
	}
	return nil
}

func (m *memStore) RecordAttempt(ctx context.Context, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempts++
	if err := m.book(ctx); err != nil {
		return err
	}
	m.state.LastAttemptAt = at
	return nil
}

func (m *memStore) RecordNoop(ctx context.Context, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noops++
	m.state.LastSuccessAt, m.state.ConsecutiveFailures, m.state.LastError = at, 0, ""
	return nil
}

func (m *memStore) RecordFailure(ctx context.Context, at time.Time, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.book(ctx); err != nil {
		return err
	}
	m.failures = append(m.failures, message)
	m.state.ConsecutiveFailures++
	m.state.LastError = message
	return nil
}

// testFeed serves the dated feed behind a "current" redirect.
type testFeed struct {
	srv       *httptest.Server
	date      string
	body      []byte
	redirect  bool
	status    int
	downloads int
}

func newTestFeed(t *testing.T, date string, body []byte) *testFeed {
	t.Helper()
	f := &testFeed{date: date, body: body, redirect: true, status: http.StatusOK}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Errorf("a conditional request was made; the dated filename is the gate")
		}
		if f.status != http.StatusOK {
			http.Error(w, "boom", f.status)
			return
		}
		if strings.HasSuffix(r.URL.Path, "current.csv.gz") && f.redirect {
			w.Header().Set("Location", "epss_scores-"+f.date+".csv.gz")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.Method == http.MethodGet {
			f.downloads++
		}
		_, _ = w.Write(f.body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *testFeed) worker(store Store) *SyncWorker {
	h := *f.srv.Client()
	h.CheckRedirect = SameHostHTTPS
	return &SyncWorker{
		Store:  store,
		Client: &Client{HTTP: &h, URL: f.srv.URL + "/epss_scores-current.csv.gz"},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    func() time.Time { return testNow },
	}
}

func work(w *SyncWorker, ctx context.Context, force bool) error {
	return w.Work(ctx, &river.Job[SyncArgs]{Args: SyncArgs{Force: force}})
}

func day(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }

func headerFor(date string) string {
	return "#model_version:v2026.06.15,score_date:" + date + "T12:00:00Z"
}

func TestSyncWorker_FirstRunApplies(t *testing.T) {
	body := gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.85,0.98", "CVE-2026-1235,0.001,0.2"))
	feed := newTestFeed(t, "2026-10-22", body)
	store := newMemStore()
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.state.ScoreDate != day(22) || store.state.RowCount != 2 || len(store.scores) != 2 || store.attempts != 1 {
		t.Errorf("state = %+v, scores = %d, attempts = %d", store.state, len(store.scores), store.attempts)
	}
}

func TestSyncWorker_SameDateIsANoopThatStillCountsAsSuccess(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.85,0.98")))
	store := newMemStore()
	store.scores["CVE-2026-1234"] = Score{CVE: "CVE-2026-1234"}
	store.state = State{ScoreDate: day(22), RowCount: 1, ConsecutiveFailures: 2, LastError: "old"}

	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if feed.downloads != 0 {
		t.Errorf("downloads = %d, want none when the dated name has not advanced", feed.downloads)
	}
	if store.noops != 1 || store.state.ConsecutiveFailures != 0 || store.state.LastError != "" || store.state.LastSuccessAt.IsZero() {
		t.Errorf("state after no-op = %+v (noops %d)", store.state, store.noops)
	}
}

func TestSyncWorker_OlderDateIsSkipped(t *testing.T) {
	feed := newTestFeed(t, "2026-10-20", gz(t, feedText(headerFor("2026-10-20"), "CVE-2026-1234,0.9,0.99")))
	store := newMemStore()
	store.scores["CVE-2026-1234"] = Score{CVE: "CVE-2026-1234", Probability: 0.1}
	store.state = State{ScoreDate: day(22), RowCount: 1}

	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if feed.downloads != 0 || store.scores["CVE-2026-1234"].Probability != 0.1 {
		t.Errorf("downloads = %d, score = %+v", feed.downloads, store.scores["CVE-2026-1234"])
	}
}

func TestSyncWorker_NoRedirectFallsThroughToDownload(t *testing.T) {
	feed := newTestFeed(t, "", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.5,0.5")))
	feed.redirect = false
	store := newMemStore()
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if feed.downloads != 1 || store.state.ScoreDate != day(22) {
		t.Errorf("downloads = %d, state = %+v", feed.downloads, store.state)
	}

	// Already applied: the download happens, the apply-time gate says no.
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if feed.downloads != 2 || store.noops != 1 {
		t.Errorf("downloads = %d, noops = %d, want a second download ending in a no-op", feed.downloads, store.noops)
	}
}

func TestSyncWorker_UnrecognisedFilenameFallsThrough(t *testing.T) {
	feed := newTestFeed(t, "latest", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.5,0.5")))
	store := newMemStore()
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.state.ScoreDate != day(22) {
		t.Errorf("state = %+v", store.state)
	}
}

func TestSyncWorker_StoresTheHeaderDateNotTheFilenameDate(t *testing.T) {
	// The filename is the authority for skipping, the header for storing.
	feed := newTestFeed(t, "2026-10-23", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.5,0.5")))
	store := newMemStore()
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.state.ScoreDate != day(22) {
		t.Errorf("score date = %v, want the header's", store.state.ScoreDate)
	}
}

func TestSyncWorker_ServerErrorRecordsAFailure(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", nil)
	feed.status = http.StatusInternalServerError
	store := newMemStore()
	err := work(feed.worker(store), context.Background(), false)
	if err == nil {
		// A 500 on the date check is "unknown"; the download then reports it.
		t.Fatal("want an error")
	}
	if len(store.failures) != 1 || store.state.ConsecutiveFailures != 1 || !strings.Contains(store.failures[0], "500") {
		t.Errorf("failures = %v, state = %+v", store.failures, store.state)
	}
	if store.applyCalls != 0 {
		t.Error("nothing may be applied after a failed download")
	}
}

func TestSyncWorker_CancelledContextStillRecordsTheFailure(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.5,0.5")))
	store := newMemStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := work(feed.worker(store), ctx, false); err == nil {
		t.Fatal("want an error from the cancelled run")
	}
	if len(store.failures) != 1 || store.state.ConsecutiveFailures != 1 {
		t.Errorf("failures = %v: the bookkeeping must survive the job's own cancellation", store.failures)
	}
	if store.lastBookCtx != nil {
		t.Errorf("bookkeeping ran on a cancelled context: %v", store.lastBookCtx)
	}
}

func TestSyncWorker_BookkeepingFailureIsBestEffort(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", nil)
	feed.status = http.StatusBadGateway
	store := newMemStore()
	store.failBook = true
	err := work(feed.worker(store), context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v, want the sync error, not the bookkeeping one", err)
	}
}

func TestSyncWorker_TruncatedFeedWritesNothing(t *testing.T) {
	full := gz(t, feedText(headerFor("2026-10-22"), manyRows(2000)...))
	feed := newTestFeed(t, "2026-10-22", full[:len(full)-30])
	store := newMemStore()
	if err := work(feed.worker(store), context.Background(), false); err == nil {
		t.Fatal("want an error for a truncated feed")
	}
	if store.applyCalls != 0 || len(store.scores) != 0 {
		t.Errorf("the validate pass must stop a bad feed before any write (apply calls %d)", store.applyCalls)
	}
}

func TestSyncWorker_RowFloor(t *testing.T) {
	body := gz(t, feedText(headerFor("2026-10-23"), manyRows(100)...))
	prior := State{ScoreDate: day(22), RowCount: 1000}

	t.Run("first run has no floor", func(t *testing.T) {
		store := newMemStore()
		if err := work(newTestFeed(t, "2026-10-23", body).worker(store), context.Background(), false); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a feed under half the previous count is rejected", func(t *testing.T) {
		store := newMemStore()
		store.state = prior
		err := work(newTestFeed(t, "2026-10-23", body).worker(store), context.Background(), false)
		if err == nil || !strings.Contains(err.Error(), "floor") {
			t.Fatalf("err = %v, want a floor error", err)
		}
		if store.applyCalls != 0 {
			t.Error("a rejected feed must not reach apply")
		}
	})

	t.Run("force accepts it", func(t *testing.T) {
		store := newMemStore()
		store.state = prior
		if err := work(newTestFeed(t, "2026-10-23", body).worker(store), context.Background(), true); err != nil {
			t.Fatal(err)
		}
		if store.state.RowCount != 100 {
			t.Errorf("row count = %d", store.state.RowCount)
		}
	})

	t.Run("an empty feed is never accepted", func(t *testing.T) {
		store := newMemStore()
		err := work(newTestFeed(t, "2026-10-23", gz(t, feedText(headerFor("2026-10-23")))).worker(store), context.Background(), true)
		if err == nil {
			t.Fatal("want an error for a feed with no rows")
		}
	})
}

func TestSyncWorker_Force(t *testing.T) {
	body := gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.7,0.9"))

	t.Run("skips the freshness gate", func(t *testing.T) {
		feed := newTestFeed(t, "2026-10-22", body)
		store := newMemStore()
		store.scores["CVE-2026-1234"] = Score{CVE: "CVE-2026-1234", Probability: 0.1}
		store.state = State{ScoreDate: day(22), RowCount: 1}
		if err := work(feed.worker(store), context.Background(), true); err != nil {
			t.Fatal(err)
		}
		if store.scores["CVE-2026-1234"].Probability != 0.7 {
			t.Errorf("a forced run must re-apply the same date: %+v", store.scores["CVE-2026-1234"])
		}
	})

	t.Run("still validates the structure", func(t *testing.T) {
		feed := newTestFeed(t, "2026-10-22", gz(t, "#model_version:v1,score_date:2026-10-22T00:00:00Z\nwrong,columns\nCVE-2026-1234,0.7,0.9\n"))
		store := newMemStore()
		if err := work(feed.worker(store), context.Background(), true); err == nil {
			t.Fatal("want a column header error")
		}
	})
}

func TestSyncWorker_TableUnderTheFloorBypassesTheDateGate(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), manyRows(1000)...)))
	store := newMemStore() // an emptied table whose state still says 1000 rows
	store.state = State{ScoreDate: day(22), RowCount: 1000}
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(store.scores) != 1000 {
		t.Errorf("scores = %d, want the empty table refilled from a same-date feed", len(store.scores))
	}
}

func TestSyncWorker_SameDateRerunIsIdempotent(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.7,0.9", "CVE-2026-1235,0.2,0.5")))
	store := newMemStore()
	w := feed.worker(store)
	if err := work(w, context.Background(), false); err != nil {
		t.Fatal(err)
	}
	// Forced re-run of identical content changes nothing.
	before := len(store.scores)
	if err := work(w, context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(store.scores) != before || store.state.RowCount != 2 {
		t.Errorf("scores = %d, state = %+v", len(store.scores), store.state)
	}
}

func TestSyncWorker_LockLoserExitsQuietly(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.7,0.9")))
	store := newMemStore()
	store.lockHeld = true
	if err := work(feed.worker(store), context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.noops != 0 || len(store.failures) != 0 || len(store.scores) != 0 {
		t.Errorf("a lock loser must not touch state: noops %d failures %v", store.noops, store.failures)
	}
}

func TestSyncWorker_CleansUpItsSpoolDirectory(t *testing.T) {
	feed := newTestFeed(t, "2026-10-22", gz(t, feedText(headerFor("2026-10-22"), "CVE-2026-1234,0.7,0.9")))
	w := feed.worker(newMemStore())
	w.TempDir = t.TempDir()
	if err := work(w, context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(w.TempDir); len(entries) != 0 {
		t.Errorf("spool left behind: %v", entries)
	}

	bad := newTestFeed(t, "2026-10-22", []byte("not gzip at all, but long enough to read\n"))
	w = bad.worker(newMemStore())
	w.TempDir = t.TempDir()
	if err := work(w, context.Background(), false); err == nil {
		t.Fatal("want an error")
	}
	if entries, _ := os.ReadDir(w.TempDir); len(entries) != 0 {
		t.Errorf("spool left behind after a failure: %v", entries)
	}
}

func TestSyncArgs_Options(t *testing.T) {
	if got := (&SyncWorker{}).Timeout(nil); got != 15*time.Minute {
		t.Errorf("Timeout = %s, want 15m", got)
	}
	opts := SyncArgs{}.InsertOpts()
	if opts.MaxAttempts != 3 {
		t.Errorf("MaxAttempts = %d", opts.MaxAttempts)
	}
	if !opts.UniqueOpts.ByArgs || len(opts.UniqueOpts.ByState) != 5 {
		t.Fatalf("UniqueOpts = %+v", opts.UniqueOpts)
	}
	for _, s := range opts.UniqueOpts.ByState {
		if s == "completed" || s == "cancelled" || s == "discarded" {
			t.Errorf("unique states must not include finished jobs: %v", s)
		}
	}
}

func TestMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	store := newMemStore()
	store.state.LastSuccessAt = time.Now().Add(-time.Hour)
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), store)
	if err != nil {
		t.Fatal(err)
	}
	m.run(context.Background(), resultApplied)
	m.bad(context.Background(), 3)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, mt := range sm.Metrics {
			got[mt.Name] = mt
		}
	}
	if sum, ok := got["epss.sync.runs"].Data.(metricdata.Sum[int64]); !ok || len(sum.DataPoints) != 1 || sum.DataPoints[0].Value != 1 {
		t.Errorf("runs = %+v", got["epss.sync.runs"].Data)
	}
	if sum, ok := got["epss.sync.bad_rows"].Data.(metricdata.Sum[int64]); !ok || sum.DataPoints[0].Value != 3 {
		t.Errorf("bad rows = %+v", got["epss.sync.bad_rows"].Data)
	}
	gauge, ok := got["epss.sync.seconds_since_success"].Data.(metricdata.Gauge[float64])
	if !ok || len(gauge.DataPoints) != 1 || gauge.DataPoints[0].Value < 3000 {
		t.Errorf("age gauge = %+v, want about an hour", got["epss.sync.seconds_since_success"].Data)
	}
	var nilMetrics *Metrics
	nilMetrics.run(context.Background(), resultFailed) // must not panic
	nilMetrics.bad(context.Background(), 1)
}
