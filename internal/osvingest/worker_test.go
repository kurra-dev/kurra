package osvingest

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/osv"
)

// fakeBucket is an http.RoundTripper standing in for OSV's bucket, serving
// one ecosystem and recording every path requested.
type fakeBucket struct {
	mu      sync.Mutex
	files   map[string]fakeResponse // by path suffix, e.g. "npm/modified_id.csv"
	failAll error
	hook    func(path string) error // returns an error to fail that request
	paths   []string
}

type fakeResponse struct {
	status int
	body   []byte
}

func newFakeBucket() *fakeBucket { return &fakeBucket{files: map[string]fakeResponse{}} }

func (b *fakeBucket) put(path, body string) {
	b.files[path] = fakeResponse{http.StatusOK, []byte(body)}
}

func (b *fakeBucket) RoundTrip(req *http.Request) (*http.Response, error) {
	path := strings.TrimPrefix(req.URL.Path, "/osv-vulnerabilities/")
	b.mu.Lock()
	b.paths = append(b.paths, path)
	failAll, hook := b.failAll, b.hook
	resp, ok := b.files[path]
	b.mu.Unlock()
	if failAll != nil {
		return nil, failAll
	}
	if hook != nil {
		if err := hook(path); err != nil {
			return nil, err
		}
	}
	if !ok {
		resp = fakeResponse{status: http.StatusNotFound}
	}
	return &http.Response{
		StatusCode: resp.status,
		Body:       io.NopCloser(bytes.NewReader(resp.body)),
		Header:     http.Header{},
		Request:    req,
	}, nil
}

func (b *fakeBucket) client() *http.Client { return &http.Client{Transport: b} }

func (b *fakeBucket) requested(path string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, p := range b.paths {
		if p == path {
			n++
		}
	}
	return n
}

func (b *fakeBucket) requestedAny() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.paths)
}

func vulnJSON(id string, modified time.Time) string {
	return fmt.Sprintf(`{"id":%q,"modified":%q}`, id, modified.Format(time.RFC3339))
}

func csvRow(modified time.Time, id string) string {
	return modified.Format(time.RFC3339) + "," + id + "\n"
}

var base = time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

func deltaJob(eco string) *river.Job[DeltaSyncArgs] {
	return &river.Job[DeltaSyncArgs]{Args: DeltaSyncArgs{Ecosystem: eco}}
}

func bootstrapJob(eco string) *river.Job[BootstrapArgs] {
	return &river.Job[BootstrapArgs]{Args: BootstrapArgs{Ecosystem: eco}}
}

func syncedState(cursor time.Time) osv.SyncState {
	return osv.SyncState{Enabled: true, KurraEcosystem: "npm", LastFullSyncAt: time.Now().Add(-24 * time.Hour), ModifiedCursor: cursor}
}

func TestDelta_NoChangesRecordsCheck(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()
	bucket.put("npm/modified_id.csv", csvRow(base, "GHSA-old"))

	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client()}
	before := time.Now()
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatalf("Work: %v", err)
	}
	got := store.syncStates["npm"]
	if got.LastCheckedAt.Before(before) {
		t.Errorf("LastCheckedAt = %v, want a check recorded", got.LastCheckedAt)
	}
	if !got.ModifiedCursor.Equal(base) || !got.LastDeltaSyncAt.IsZero() {
		t.Errorf("state = %+v, want cursor and delta time untouched", got)
	}
	if len(store.upsertedIDs()) != 0 {
		t.Errorf("upserted %v, want nothing", store.upsertedIDs())
	}
}

// One record that the list names but the bucket no longer has does not fail the
// job or hold the cursor back.
func TestDelta_MissingRecordIsSkipped(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()
	t1, t2, t3 := base.Add(time.Hour), base.Add(2*time.Hour), base.Add(3*time.Hour)
	bucket.put("npm/modified_id.csv", csvRow(t3, "GHSA-3")+csvRow(t2, "GHSA-gone")+csvRow(t1, "GHSA-1"))
	bucket.put("npm/GHSA-1.json", vulnJSON("GHSA-1", t1))
	bucket.put("npm/GHSA-3.json", vulnJSON("GHSA-3", t3))

	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client()}
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatalf("Work: %v (a 404 on one id must not fail the job)", err)
	}
	ids := store.upsertedIDs()
	slices.Sort(ids)
	if want := []string{"GHSA-1", "GHSA-3"}; !slices.Equal(ids, want) {
		t.Errorf("upserted = %v, want %v", ids, want)
	}
	if got := store.syncStates["npm"].ModifiedCursor; !got.Equal(t3) {
		t.Errorf("cursor = %v, want %v", got, t3)
	}
}

// Other client errors on a record still fail the job: only a missing record is
// benign.
func TestDelta_ServerErrorOnRecordFailsJob(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()
	bucket.put("npm/modified_id.csv", csvRow(base.Add(time.Hour), "GHSA-1"))
	bucket.files["npm/GHSA-1.json"] = fakeResponse{status: http.StatusInternalServerError}

	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client()}
	if err := w.Work(context.Background(), deltaJob("npm")); err == nil {
		t.Fatal("a 500 on a record must fail the job")
	}
	if got := store.syncStates["npm"].ModifiedCursor; !got.Equal(base) {
		t.Errorf("cursor = %v, want it held at %v", got, base)
	}
}

// Rows sharing a timestamp that straddle where a chunk would end are all
// processed: nothing is lost to the strict cursor comparison on the next run.
func TestDelta_ChunkedCatchUpLosesNothingAtEqualTimestamps(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()

	at := func(h int) time.Time { return base.Add(time.Duration(h) * time.Hour) }
	// Newest first, as the bucket serves it. Chunk size 2 would cut inside the
	// three rows at hour 3.
	rows := []struct {
		id string
		h  int
	}{{"g", 5}, {"f", 4}, {"e", 3}, {"d", 3}, {"c", 3}, {"b", 2}, {"a", 1}}
	var csv strings.Builder
	var want []string
	for _, r := range rows {
		csv.WriteString(csvRow(at(r.h), r.id))
		bucket.put("npm/"+r.id+".json", vulnJSON(r.id, at(r.h)))
		want = append(want, r.id)
	}
	bucket.put("npm/modified_id.csv", csv.String())
	slices.Sort(want)

	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client(), chunkThreshold: 3, chunkSize: 2}
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatalf("Work: %v", err)
	}
	got := store.upsertedIDs()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("upserted = %v, want every row %v", got, want)
	}
	if c := store.syncStates["npm"].ModifiedCursor; !c.Equal(at(5)) {
		t.Errorf("cursor = %v, want %v", c, at(5))
	}

	// A second run finds nothing pending.
	store.mu.Lock()
	store.upserted = nil
	store.mu.Unlock()
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatal(err)
	}
	if len(store.upsertedIDs()) != 0 {
		t.Errorf("second run re-upserted %v", store.upsertedIDs())
	}
}

// A job that fails part-way through keeps the chunks it finished: the retry
// resumes after the committed cursor and does not fetch them again.
func TestDelta_ResumesAfterMidRunFailure(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()

	var csv strings.Builder
	for h := 6; h >= 1; h-- { // six distinct timestamps, newest first
		id := fmt.Sprintf("r%d", h)
		csv.WriteString(csvRow(base.Add(time.Duration(h)*time.Hour), id))
		bucket.put("npm/"+id+".json", vulnJSON(id, base.Add(time.Duration(h)*time.Hour)))
	}
	bucket.put("npm/modified_id.csv", csv.String())

	// Chunks of two: r1 r2 | r3 r4 | r5 r6. The third chunk's first fetch dies, as
	// when the job's time runs out.
	timedOut := errors.New("job timed out")
	bucket.hook = func(path string) error {
		if path == "npm/r5.json" {
			return timedOut
		}
		return nil
	}
	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client(), chunkThreshold: 3, chunkSize: 2}
	if err := w.Work(ctx, deltaJob("npm")); !errors.Is(err, timedOut) {
		t.Fatalf("first Work = %v, want the mid-run failure", err)
	}
	if got, want := store.syncStates["npm"].ModifiedCursor, base.Add(4*time.Hour); !got.Equal(want) {
		t.Fatalf("cursor after the failure = %v, want the end of the last completed chunk %v", got, want)
	}

	bucket.hook = nil
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for _, done := range []string{"r1", "r2", "r3", "r4"} {
		if n := bucket.requested("npm/" + done + ".json"); n != 1 {
			t.Errorf("%s fetched %d times, want once (its chunk was committed)", done, n)
		}
	}
	if got := store.syncStates["npm"].ModifiedCursor; !got.Equal(base.Add(6 * time.Hour)) {
		t.Errorf("final cursor = %v", got)
	}
	// The failed chunk may already have written some of its records; the
	// retry repeats them harmlessly.
	ids := store.upsertedIDs()
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if want := []string{"r1", "r2", "r3", "r4", "r5", "r6"}; !slices.Equal(ids, want) {
		t.Errorf("upserted = %v, want %v", ids, want)
	}
}

// A large backlog on an ecosystem nobody has successfully checked for a month
// flags it for a new full import instead of catching up.
func TestDelta_StaleLargeBacklogFlagsBootstrap(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	st := syncedState(base)
	st.LastFullSyncAt = time.Now().Add(-45 * 24 * time.Hour)
	store.syncStates["npm"] = st
	bucket := newFakeBucket()
	var csv strings.Builder
	for h := 5; h >= 1; h-- {
		csv.WriteString(csvRow(base.Add(time.Duration(h)*time.Hour), fmt.Sprintf("r%d", h)))
	}
	bucket.put("npm/modified_id.csv", csv.String())

	w := &DeltaSyncWorker{Store: store, httpClient: bucket.client(), chunkThreshold: 3, chunkSize: 2}
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatalf("Work: %v", err)
	}
	got := store.syncStates["npm"]
	if !got.BootstrapAttemptedAt.Equal(staleMarker) || got.BootstrapFailures != 0 {
		t.Errorf("state = %+v, want the stale flag set", got)
	}
	if !needsBootstrap(got) || !bootstrapDue(got, time.Now()) {
		t.Error("a flagged ecosystem must read as due a bootstrap right away")
	}
	if len(store.upsertedIDs()) != 0 || bucket.requestedAny() != 1 {
		t.Errorf("fetched %v after the list; want no record work", bucket.paths)
	}

	// Once flagged, a queued delta does nothing and does not reset the flag.
	if err := w.Work(ctx, deltaJob("npm")); err != nil {
		t.Fatal(err)
	}
	if bucket.requestedAny() != 1 {
		t.Errorf("flagged delta fetched %v, want nothing more", bucket.paths)
	}
}

// A small backlog on a stale ecosystem, or any backlog on a recently checked
// one, is caught up normally.
func TestDelta_StaleOnlyCountsWithLargeBacklog(t *testing.T) {
	for name, tc := range map[string]struct {
		age       time.Duration
		threshold int
	}{
		"old but small backlog":   {45 * 24 * time.Hour, 100},
		"large backlog but fresh": {time.Hour, 1},
	} {
		store := newFakeStore()
		st := syncedState(base)
		st.LastFullSyncAt = time.Now().Add(-tc.age)
		store.syncStates["npm"] = st
		bucket := newFakeBucket()
		bucket.put("npm/modified_id.csv", csvRow(base.Add(2*time.Hour), "b")+csvRow(base.Add(time.Hour), "a"))
		bucket.put("npm/a.json", vulnJSON("a", base.Add(time.Hour)))
		bucket.put("npm/b.json", vulnJSON("b", base.Add(2*time.Hour)))
		w := &DeltaSyncWorker{Store: store, httpClient: bucket.client(), chunkThreshold: tc.threshold, chunkSize: 1}
		if err := w.Work(context.Background(), deltaJob("npm")); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !store.syncStates["npm"].BootstrapAttemptedAt.IsZero() {
			t.Errorf("%s: flagged for a new import", name)
		}
		ids := store.upsertedIDs()
		slices.Sort(ids)
		if !slices.Equal(ids, []string{"a", "b"}) {
			t.Errorf("%s: upserted %v, want [a b]", name, ids)
		}
	}
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func countLines(out, substr string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}

// With no network at all: the ecosystem's data and cursors do not move, each
// attempt logs one warning, the coordinator spaces the next attempts out, a
// restart does not skip the wait, and no delta job is ever enqueued.
func TestNoEgress_BacksOffWithoutTouchingState(t *testing.T) {
	ctx := context.Background()
	logs := captureLogs(t)
	store := newFakeStore()
	t0 := time.Now()
	if _, err := store.EnableEcosystem(ctx, "npm", "npm"); err != nil {
		t.Fatal(err)
	}
	bucket := newFakeBucket()
	bucket.failAll = errors.New("dial tcp: network unreachable")
	w := &BootstrapWorker{Store: store, httpClient: bucket.client()}

	for attempt := 1; attempt <= 3; attempt++ {
		err := w.Work(ctx, bootstrapJob("npm"))
		if err == nil {
			t.Fatal("bootstrap with no egress reported success")
		}
		var cancel *rivertype.JobCancelError
		if errors.As(err, &cancel) {
			t.Fatal("a network failure must retry, not cancel the job")
		}
		got := store.syncStates["npm"]
		if got.BootstrapFailures != attempt || got.BootstrapAttemptedAt.Before(t0) {
			t.Errorf("attempt %d: state = %+v", attempt, got)
		}
		if !got.Enabled || !got.LastFullSyncAt.IsZero() || !got.ModifiedCursor.IsZero() || !got.LastDeltaSyncAt.IsZero() {
			t.Errorf("attempt %d: state = %+v, want everything but the attempt bookkeeping untouched", attempt, got)
		}
	}
	if n := countLines(logs.String(), "level=WARN"); n != 3 {
		t.Errorf("%d warnings for 3 attempts, want one each:\n%s", n, logs)
	}
	if len(store.upsertedIDs()) != 0 {
		t.Error("data was written")
	}

	// Three failures: the wait is 8h. The coordinator and a restarting
	// Reconcile both hold off until then, and neither enqueues a delta.
	failedAt := store.syncStates["npm"].BootstrapAttemptedAt
	now := failedAt.Add(8*time.Hour - time.Second)
	enq := &fakeEnqueuer{}
	coord := &DeltaSyncCoordinatorWorker{Store: store, Enqueuer: enq, now: func() time.Time { return now }}
	if err := coord.Work(ctx, &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatal(err)
	}
	rec := &recordingEnqueuer{}
	if err := reconcileTo(ctx, store, rec, &recordingAudit{}, []string{"npm"}, reasonUnsupported); err != nil {
		t.Fatal(err)
	}
	if len(enq.inserted) != 0 || len(rec.bootstraps) != 0 {
		t.Errorf("inside the backoff: coordinator enqueued %v, reconcile %v; want nothing", enq.inserted, rec.bootstraps)
	}

	now = failedAt.Add(8 * time.Hour)
	if err := coord.Work(ctx, &river.Job[DeltaSyncCoordinatorArgs]{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"bootstrap npm"}; !slices.Equal(enq.inserted, want) {
		t.Errorf("after the backoff: enqueued %v, want %v", enq.inserted, want)
	}
}

// A permanent client error cancels the job instead of burning its attempts; a
// throttle or a server error retries.
func TestBootstrap_PermanentStatusCancelsJob(t *testing.T) {
	for status, wantCancel := range map[int]bool{
		http.StatusNotFound:        true,
		http.StatusForbidden:       true,
		http.StatusTooManyRequests: false,
		http.StatusRequestTimeout:  false,
		http.StatusBadGateway:      false,
	} {
		store := newFakeStore()
		if _, err := store.EnableEcosystem(context.Background(), "npm", "npm"); err != nil {
			t.Fatal(err)
		}
		bucket := newFakeBucket()
		bucket.files["npm/all.zip"] = fakeResponse{status: status}
		err := (&BootstrapWorker{Store: store, httpClient: bucket.client()}).Work(context.Background(), bootstrapJob("npm"))
		var cancel *rivertype.JobCancelError
		if got := errors.As(err, &cancel); got != wantCancel {
			t.Errorf("status %d: cancel = %v (err %v), want %v", status, got, err, wantCancel)
		}
		if err == nil {
			t.Errorf("status %d: no error", status)
		}
		if got := store.syncStates["npm"].BootstrapFailures; got != 1 {
			t.Errorf("status %d: failures = %d, want the attempt counted", status, got)
		}
	}
}

// A context cancelled because the process is shutting down says nothing about
// the ecosystem and is not counted as a failed attempt.
func TestBootstrap_ShutdownIsNotAFailure(t *testing.T) {
	store := newFakeStore()
	if _, err := store.EnableEcosystem(context.Background(), "npm", "npm"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	bucket := newFakeBucket()
	bucket.hook = func(string) error {
		cancel() // shutdown arrives mid-download
		return context.Canceled
	}
	logs := captureLogs(t)

	err := (&BootstrapWorker{Store: store, httpClient: bucket.client()}).Work(ctx, bootstrapJob("npm"))
	if err == nil {
		t.Fatal("expected the cancellation to surface")
	}
	got := store.syncStates["npm"]
	if got.BootstrapFailures != 0 || !got.BootstrapAttemptedAt.IsZero() {
		t.Errorf("state = %+v, want no failure recorded", got)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("shutdown logged a warning: %s", logs)
	}
}

// A job whose own time limit expired is a real failure.
func TestBootstrap_DeadlineIsAFailure(t *testing.T) {
	store := newFakeStore()
	if _, err := store.EnableEcosystem(context.Background(), "npm", "npm"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	bucket := newFakeBucket()
	bucket.hook = func(string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := (&BootstrapWorker{Store: store, httpClient: bucket.client()}).Work(ctx, bootstrapJob("npm")); err == nil {
		t.Fatal("expected an error")
	}
	if got := store.syncStates["npm"].BootstrapFailures; got != 1 {
		t.Errorf("failures = %d, want the timeout counted", got)
	}
}

func zipOf(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A bootstrap that succeeds imports the archive, sets the baseline and clears
// any earlier failure bookkeeping.
func TestBootstrap_SuccessResetsBackoff(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	if _, err := store.EnableEcosystem(ctx, "npm", "npm"); err != nil {
		t.Fatal(err)
	}
	store.syncStates["npm"] = func() osv.SyncState {
		s := store.syncStates["npm"]
		s.BootstrapAttemptedAt, s.BootstrapFailures = time.Now().Add(-time.Hour), 4
		return s
	}()
	bucket := newFakeBucket()
	newest := base.Add(2 * time.Hour)
	bucket.files["npm/all.zip"] = fakeResponse{http.StatusOK, zipOf(t, map[string]string{
		"GHSA-1.json": vulnJSON("GHSA-1", base),
		"GHSA-2.json": vulnJSON("GHSA-2", newest),
	})}

	if err := (&BootstrapWorker{Store: store, httpClient: bucket.client()}).Work(ctx, bootstrapJob("npm")); err != nil {
		t.Fatalf("Work: %v", err)
	}
	got := store.syncStates["npm"]
	if got.LastFullSyncAt.IsZero() || !got.ModifiedCursor.Equal(newest) || got.LastCheckedAt.IsZero() {
		t.Errorf("state = %+v, want a baseline recorded", got)
	}
	if got.BootstrapFailures != 0 || !got.BootstrapAttemptedAt.IsZero() {
		t.Errorf("state = %+v, want the failure bookkeeping cleared", got)
	}
	if needsBootstrap(got) {
		t.Error("a bootstrapped ecosystem must not read as needing one")
	}
}

// A synced ecosystem's delta against a bucket with the usual pieces works end
// to end through the worker, with batching and the cursor.
func TestDelta_EndToEnd(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()
	t1 := base.Add(time.Hour)
	bucket.put("npm/modified_id.csv", csvRow(t1, "GHSA-1"))
	bucket.put("npm/GHSA-1.json", vulnJSON("GHSA-1", t1))
	if err := (&DeltaSyncWorker{Store: store, httpClient: bucket.client()}).Work(context.Background(), deltaJob("npm")); err != nil {
		t.Fatal(err)
	}
	got := store.syncStates["npm"]
	if !slices.Equal(store.upsertedIDs(), []string{"GHSA-1"}) || !got.ModifiedCursor.Equal(t1) || got.LastDeltaSyncAt.IsZero() || got.LastCheckedAt.IsZero() {
		t.Errorf("state = %+v, upserted = %v", got, store.upsertedIDs())
	}
}
