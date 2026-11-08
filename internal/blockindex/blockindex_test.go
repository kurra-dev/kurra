package blockindex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/policy"
)

type upsertCall struct {
	event Event
	count int64
}

type fakeStore struct {
	calls        []upsertCall
	open         []Entry
	statuss      map[string]string
	changes      []Change
	pruned       time.Time
	agedResolved bool
}

func (f *fakeStore) ListOpen(_ context.Context, _ []string, afterID string, limit int) ([]Entry, error) {
	var out []Entry
	for _, e := range f.open {
		if e.ID > afterID && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) SetStatus(_ context.Context, _, id, status string, ch Change) (Entry, error) {
	if f.statuss == nil {
		f.statuss = map[string]string{}
	}
	f.statuss[id] = status
	f.changes = append(f.changes, ch)
	return Entry{ID: id, Status: status}, nil
}

func (f *fakeStore) ListAcross(context.Context, []string, Filter) (Page, error) { return Page{}, nil }

func (f *fakeStore) ActiveVersions(context.Context, string, string, string) ([]RefusedFile, error) {
	return nil, nil
}

func (f *fakeStore) ResolveAged(context.Context, time.Time) (int64, error) {
	f.agedResolved = true
	return 0, nil
}

func (f *fakeStore) PruneResolved(_ context.Context, cutoff time.Time) (int64, error) {
	f.pruned = cutoff
	return 0, nil
}

func (f *fakeStore) Upsert(_ context.Context, e Event, count int64, _ time.Time) error {
	f.calls = append(f.calls, upsertCall{e, count})
	return nil
}

func (f *fakeStore) MarkExcepted(context.Context, string, string, string, string, []string, bool, Change) error {
	return nil
}

func (f *fakeStore) Resolve(context.Context, string, string, string, string, []string, Change) error {
	return nil
}

func (f *fakeStore) List(context.Context, string, Filter) (Page, error) { return Page{}, nil }
func (f *fakeStore) Get(context.Context, string, string) (Entry, error) { return Entry{}, ErrNotFound }

func TestRecorder_CoalescesRepeatsWithinInterval(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	e := Event{TenantID: "t1", Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Gate: policy.GateAdvisory, Decision: policy.Block}

	r.Record(ctx, e) // first refusal writes immediately
	r.Record(ctx, e)
	r.Record(ctx, e)
	if len(store.calls) != 1 || store.calls[0].count != 1 {
		t.Fatalf("after three refusals in one minute: calls = %+v, want one write of 1", store.calls)
	}

	now = now.Add(recordInterval)
	r.Record(ctx, e)
	if len(store.calls) != 2 || store.calls[1].count != 3 {
		t.Fatalf("calls = %+v, want a second write carrying the 2 held refusals plus this one", store.calls)
	}

	other := e
	other.Gate = policy.GateLicense
	r.Record(ctx, other)
	if len(store.calls) != 3 {
		t.Fatalf("a different gate is its own entry: calls = %+v", store.calls)
	}
}

type fakeRechecker struct {
	statuses map[string]string
	err      map[string]error
	orgs     []string
}

func (f *fakeRechecker) Recheck(_ context.Context, orgID string, e Entry) (string, error) {
	f.orgs = append(f.orgs, orgID)
	return f.statuses[e.ID], f.err[e.ID]
}

func (f *fakeRechecker) Gates() []string { return []string{policy.GateAdvisory} }

// The re-check job pages every open entry, stores changed statuses, keeps
// going past a failed entry, and resolves each tenant's organization once.
func TestRecheckWorker(t *testing.T) {
	store := &fakeStore{}
	for i := range recheckPageSize + 2 {
		store.open = append(store.open, Entry{ID: fmt.Sprintf("e%04d", i), TenantID: "t1", Status: StatusActive})
	}
	rechecker := &fakeRechecker{
		statuses: map[string]string{"e0000": StatusResolved, "e0201": StatusExcepted, "e0002": StatusActive},
		err:      map[string]error{"e0001": errors.New("advisories unavailable")},
	}
	lookups := 0
	w := &RecheckWorker{Store: store, Rechecker: rechecker, OrgOf: func(context.Context, string) (string, error) {
		lookups++
		return "o1", nil
	}}
	if err := w.Work(context.Background(), &river.Job[RecheckArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(rechecker.orgs) != recheckPageSize+2 || lookups != 1 {
		t.Fatalf("rechecked %d entries with %d org lookups", len(rechecker.orgs), lookups)
	}
	if len(store.statuss) != 2 || store.statuss["e0000"] != StatusResolved || store.statuss["e0201"] != StatusExcepted {
		t.Fatalf("stored statuses = %v", store.statuss)
	}
	for _, ch := range store.changes {
		if ch != (Change{Cause: CauseRecheck}) {
			t.Errorf("change = %+v, want a re-check by nobody", ch)
		}
	}
	if !store.agedResolved {
		t.Error("aged entries were not resolved")
	}
}

// Without a rechecker the job still resolves aged entries.
func TestRecheckWorker_NoRechecker(t *testing.T) {
	store := &fakeStore{}
	if err := (&RecheckWorker{Store: store}).Work(context.Background(), &river.Job[RecheckArgs]{}); err != nil || !store.agedResolved {
		t.Fatalf("Work = %v, aged resolved = %v", err, store.agedResolved)
	}
}

func TestRecheckers_DispatchByGate(t *testing.T) {
	advisory := &fakeRechecker{statuses: map[string]string{"e": StatusResolved}}
	rs := Recheckers{advisory, gateRechecker{gate: policy.GateReputation, status: StatusExcepted}}
	if got := rs.Gates(); len(got) != 2 {
		t.Fatalf("Gates = %v", got)
	}
	if s, _ := rs.Recheck(context.Background(), "o", Entry{ID: "e", Gate: policy.GateReputation}); s != StatusExcepted {
		t.Errorf("reputation entry = %q", s)
	}
	if s, _ := rs.Recheck(context.Background(), "o", Entry{ID: "e", Gate: policy.GateAdvisory}); s != StatusResolved {
		t.Errorf("advisory entry = %q", s)
	}
	if s, _ := rs.Recheck(context.Background(), "o", Entry{ID: "e", Gate: policy.GateMinAge}); s != "" {
		t.Errorf("unhandled gate = %q, want left alone", s)
	}
}

type gateRechecker struct{ gate, status string }

func (g gateRechecker) Gates() []string { return []string{g.gate} }
func (g gateRechecker) Recheck(context.Context, string, Entry) (string, error) {
	return g.status, nil
}

func TestPruneWorker_UsesRetention(t *testing.T) {
	store := &fakeStore{}
	if err := (&PruneWorker{Store: store}).Work(context.Background(), &river.Job[PruneArgs]{}); err != nil {
		t.Fatal(err)
	}
	if age := time.Since(store.pruned); age < ResolvedRetention || age > ResolvedRetention+time.Minute {
		t.Fatalf("cutoff %v ago, want %v", age, ResolvedRetention)
	}
}

// Counts held back between writes are written by Flush, so none are lost.
func TestRecorder_FlushWritesHeldCounts(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	e := Event{TenantID: "t1", Ecosystem: "npm", Name: "multer", Version: "2.2.0", Gate: policy.GateAdvisory, Decision: policy.Block}

	r.Record(ctx, e) // written at once
	r.Record(ctx, e)
	r.Record(ctx, e)
	r.Flush(ctx)
	r.Flush(ctx) // nothing left

	var total int64
	for _, c := range store.calls {
		total += c.count
	}
	if total != 3 || len(store.calls) != 2 {
		t.Errorf("refusal writes = %+v, want 3 counted over 2 writes", store.calls)
	}
}

// A flush writes refusals counted earlier; it must not undo an exception or a
// resolution that has happened since, which a write for a new refusal does.
func TestRecorder_FlushIsBacklogNotAFreshRefusal(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	e := Event{TenantID: "t1", Ecosystem: "npm", Name: "multer", Version: "2.2.0", Gate: policy.GateAdvisory, Decision: policy.Block}

	r.Record(ctx, e) // a fresh refusal, written at once
	r.Record(ctx, e) // held back
	r.Flush(ctx)

	if len(store.calls) != 2 {
		t.Fatalf("writes = %+v, want the fresh refusal and the flush", store.calls)
	}
	if store.calls[0].event.Backlog {
		t.Error("a fresh refusal must reactivate its entry")
	}
	if !store.calls[1].event.Backlog {
		t.Error("a flush of held-back counts must not reactivate its entry")
	}

	// Once the interval has passed the next refusal is fresh again, and it
	// carries any counts still held.
	now = now.Add(2 * recordInterval)
	r.Record(ctx, e)
	if last := store.calls[len(store.calls)-1]; last.event.Backlog {
		t.Error("a refusal after the interval is a fresh refusal")
	}
}

func TestRecorder_IgnoresAllowAndTenantless(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	r.Record(context.Background(), Event{TenantID: "t1", Decision: policy.Allow})
	r.Record(context.Background(), Event{Decision: policy.Block})
	if len(store.calls) != 0 {
		t.Fatalf("calls = %+v, want none", store.calls)
	}
}

// A refusal naming a gate policy.Gates does not list is dropped and logged, not
// written: the database no longer rejects it, so this is where it is caught.
func TestRecorder_DropsAnUnknownGate(t *testing.T) {
	store := &fakeStore{}
	var logs bytes.Buffer
	r := NewRecorder(store, slog.New(slog.NewTextHandler(&logs, nil)))
	r.Record(context.Background(), Event{TenantID: "t1", Ecosystem: "npm", Name: "x", Gate: "nonsense", Decision: policy.Block})
	if len(store.calls) != 0 {
		t.Fatalf("calls = %+v, want none", store.calls)
	}
	if !strings.Contains(logs.String(), "unknown gate") {
		t.Fatalf("no log of the dropped refusal: %q", logs.String())
	}
}

// stuckStore is a Store whose writes wait for their context to end, like a
// database that has stopped answering.
type stuckStore struct {
	*fakeStore
	stuck       atomic.Bool
	attempts    atomic.Int32
	sawDeadline atomic.Bool
}

func (s *stuckStore) Upsert(ctx context.Context, e Event, count int64, at time.Time) error {
	if !s.stuck.Load() {
		return s.fakeStore.Upsert(ctx, e, count, at)
	}
	s.attempts.Add(1)
	if _, ok := ctx.Deadline(); ok {
		s.sawDeadline.Store(true)
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestRecorder_AbandonsAStuckStoreWrite(t *testing.T) {
	refusal := Event{TenantID: "t1", Ecosystem: "npm", Name: "multer", Version: "2.2.0", Gate: policy.GateAdvisory, Decision: policy.Block}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name string
		// run drives the Recorder against a store that is stuck from the start
		// of the call; it returns when the Recorder does.
		run func(r *Recorder, s *stuckStore)
	}{
		{"a refusal on the request path", func(r *Recorder, s *stuckStore) {
			s.stuck.Store(true)
			r.Record(context.Background(), refusal)
		}},
		{"a refusal whose request was already cancelled", func(r *Recorder, s *stuckStore) {
			s.stuck.Store(true)
			r.Record(cancelled, refusal)
		}},
		{"a flush of held-back counts", func(r *Recorder, s *stuckStore) {
			r.Record(context.Background(), refusal) // written
			r.Record(context.Background(), refusal) // held back
			s.stuck.Store(true)
			r.Flush(context.Background())
		}},
		{"the final flush when Run's context ends", func(r *Recorder, s *stuckStore) {
			r.Record(context.Background(), refusal)
			r.Record(context.Background(), refusal)
			s.stuck.Store(true)
			ctx, stop := context.WithCancel(context.Background())
			stop()
			r.Run(ctx)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &stuckStore{fakeStore: &fakeStore{}}
			r := NewRecorder(store, nil)
			r.writeTimeout.Store(int64(50 * time.Millisecond))

			start := time.Now()
			done := make(chan struct{})
			go func() { defer close(done); tc.run(r, store) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the Recorder is still waiting on a stuck store")
			}
			if took := time.Since(start); took < 40*time.Millisecond {
				t.Errorf("returned after %v: the write was not attempted against the stuck store", took)
			}
			if store.attempts.Load() == 0 {
				t.Error("no write reached the stuck store")
			}
			if !store.sawDeadline.Load() {
				t.Error("the write ran without a deadline")
			}
		})
	}
}

func TestRecorder_WriteTimeoutDefaultsAndMayChangeWhileRunning(t *testing.T) {
	r := NewRecorder(&fakeStore{}, nil)
	if got := time.Duration(r.writeTimeout.Load()); got != defaultWriteTimeout {
		t.Fatalf("default write timeout = %v, want %v", got, defaultWriteTimeout)
	}
	// Read and written from different goroutines, for the race detector.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			r.writeTimeout.Store(int64(time.Second))
		}
	}()
	go func() {
		defer wg.Done()
		e := Event{TenantID: "t1", Ecosystem: "npm", Name: "n", Version: "1", Gate: policy.GateAdvisory, Decision: policy.Block}
		for range 100 {
			r.Record(context.Background(), e)
		}
	}()
	wg.Wait()
}
