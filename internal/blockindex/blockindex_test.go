package blockindex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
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
	pruned       time.Time
	agedResolved bool
	touched      []string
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

func (f *fakeStore) SetStatus(_ context.Context, _, id, status string) (Entry, error) {
	if f.statuss == nil {
		f.statuss = map[string]string{}
	}
	f.statuss[id] = status
	return Entry{ID: id, Status: status}, nil
}

func (f *fakeStore) ListAcross(context.Context, []string, Filter) (Page, error) { return Page{}, nil }

func (f *fakeStore) ActiveVersions(context.Context, string, string, string) ([]RefusedFile, error) {
	return nil, nil
}

func (f *fakeStore) TouchListed(_ context.Context, _, _, name string, count int64, _ time.Time) error {
	f.touched = append(f.touched, fmt.Sprintf("%s:%d", name, count))
	return nil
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

func (f *fakeStore) MarkExcepted(context.Context, string, string, string, string, []string, bool) error {
	return nil
}

func (f *fakeStore) Resolve(context.Context, string, string, string, string, []string) error {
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

// Listings that hide refused versions count against them, coalesced per
// package like refusals.
func TestRecorder_RecordListing(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	ctx := context.Background()

	r.RecordListing(ctx, "t1", "npm", "multer")
	r.RecordListing(ctx, "t1", "npm", "multer")
	now = now.Add(recordInterval)
	r.RecordListing(ctx, "t1", "npm", "multer")
	r.RecordListing(ctx, "", "npm", "multer")
	if want := []string{"multer:1", "multer:2"}; !slices.Equal(store.touched, want) {
		t.Fatalf("touched = %v, want %v", store.touched, want)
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
	r.RecordListing(ctx, "t1", "npm", "multer") // written at once
	r.RecordListing(ctx, "t1", "npm", "multer")
	r.Flush(ctx)
	r.Flush(ctx) // nothing left

	var total int64
	for _, c := range store.calls {
		total += c.count
	}
	if total != 3 || len(store.calls) != 2 {
		t.Errorf("refusal writes = %+v, want 3 counted over 2 writes", store.calls)
	}
	if want := []string{"multer:1", "multer:1"}; !slices.Equal(store.touched, want) {
		t.Errorf("listing writes = %v, want %v", store.touched, want)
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
