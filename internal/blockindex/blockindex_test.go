package blockindex

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/policy"
)

type upsertCall struct {
	event Event
	count int64
}

type fakeStore struct{ calls []upsertCall }

func (f *fakeStore) Upsert(_ context.Context, e Event, count int64, _ time.Time) error {
	f.calls = append(f.calls, upsertCall{e, count})
	return nil
}

func (f *fakeStore) MarkExcepted(context.Context, string, string, string, string, []string, bool) error {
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

func TestRecorder_IgnoresAllowAndTenantless(t *testing.T) {
	store := &fakeStore{}
	r := NewRecorder(store, nil)
	r.Record(context.Background(), Event{TenantID: "t1", Decision: policy.Allow})
	r.Record(context.Background(), Event{Decision: policy.Block})
	if len(store.calls) != 0 {
		t.Fatalf("calls = %+v, want none", store.calls)
	}
}
