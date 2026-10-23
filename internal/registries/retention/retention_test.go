package retention_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/retention"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeStore is an in-memory registries store with just the purge methods.
// Its ListPurgeDue is deliberately coarse, like the real one, and honours
// the limit.
type fakeStore struct {
	mu      sync.Mutex
	rows    map[string]registries.Registry
	order   []string
	listErr error
	listed  int
}

func newFakeStore() *fakeStore { return &fakeStore{rows: map[string]registries.Registry{}} }

func (f *fakeStore) add(id, tenant string, state registries.State, deletedAgo time.Duration, retentionDays int, now time.Time) registries.Registry {
	r := registries.Registry{
		ID: id, TenantID: tenant, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted,
		Slug: id, State: state, RetentionDays: retentionDays,
	}
	if state != registries.StateActive {
		d := now.Add(-deletedAgo)
		r.DeletedAt = &d
	}
	if state == registries.StatePurged {
		p := now
		r.PurgedAt = &p
	}
	f.rows[id] = r
	f.order = append(f.order, id)
	return r
}

func (f *fakeStore) ListPurgeDue(_ context.Context, _ time.Time, limit int) ([]registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed++
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []registries.Registry
	for _, id := range f.order {
		r := f.rows[id]
		if r.State == registries.StateRemoved || (r.State == registries.StatePurged && r.ContentDeletedAt == nil) {
			out = append(out, r)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (f *fakeStore) MarkPurged(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok || r.TenantID != tenantID {
		return registries.Registry{}, registries.ErrNotFound
	}
	switch r.State {
	case registries.StateActive:
		return registries.Registry{}, registries.ErrState
	case registries.StateRemoved:
		now := time.Now()
		r.State, r.PurgedAt = registries.StatePurged, &now
		f.rows[id] = r
	}
	return r, nil
}

func (f *fakeStore) MarkContentDeleted(_ context.Context, tenantID, id string) (registries.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok || r.TenantID != tenantID {
		return registries.Registry{}, registries.ErrNotFound
	}
	if r.State != registries.StatePurged {
		return registries.Registry{}, registries.ErrState
	}
	if r.ContentDeletedAt == nil {
		now := time.Now()
		r.ContentDeletedAt = &now
		f.rows[id] = r
	}
	return r, nil
}

func (f *fakeStore) get(id string) registries.Registry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[id]
}

// restore pretends an admin restored the registry between the list and the purge.
func (f *fakeStore) restore(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rows[id]
	r.State, r.DeletedAt = registries.StateActive, nil
	f.rows[id] = r
}

type recordingAudit struct {
	mu     sync.Mutex
	events []audit.Event
	err    error
}

func (a *recordingAudit) Record(_ context.Context, e audit.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return a.err
}

// flakyPrefixStore fails DeletePrefix for the prefixes in failing.
type flakyPrefixStore struct {
	*memstore.Store
	mu      sync.Mutex
	failing map[string]bool
	calls   map[string]int
}

func (s *flakyPrefixStore) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	s.mu.Lock()
	s.calls[prefix]++
	fail := s.failing[prefix]
	s.mu.Unlock()
	if fail {
		return 0, errors.New("storage unavailable")
	}
	return s.Store.DeletePrefix(ctx, prefix)
}

type env struct {
	clock   *clock
	store   *fakeStore
	content *flakyPrefixStore
	audit   *recordingAudit
	job     *retention.Job
}

func newEnv(t *testing.T, batch int) *env {
	t.Helper()
	e := &env{
		clock:   &clock{t: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)},
		store:   newFakeStore(),
		content: &flakyPrefixStore{Store: memstore.New(), failing: map[string]bool{}, calls: map[string]int{}},
		audit:   &recordingAudit{},
	}
	e.job = &retention.Job{
		Source: e.store,
		Purger: registries.Purger{
			Store:   e.store,
			Content: func(context.Context, string) (storage.Store, error) { return e.content, nil },
		},
		Auditor: e.audit, Now: e.clock.Now, BatchSize: batch,
	}
	return e
}

func (e *env) put(t *testing.T, key string) {
	t.Helper()
	if _, err := e.content.Put(context.Background(), key, strings.NewReader("data")); err != nil {
		t.Fatal(err)
	}
}

func (e *env) has(key string) bool {
	_, err := e.content.Get(context.Background(), key)
	return err == nil
}

const day = 24 * time.Hour

func TestRunPurgesOnlyPastRetention(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	e.store.add("r-old", "t1", registries.StateRemoved, 40*day, 30, now)
	e.store.add("r-fresh", "t1", registries.StateRemoved, 10*day, 30, now)
	e.store.add("r-short", "t2", registries.StateRemoved, 3*day, 2, now)
	e.store.add("r-active", "t1", registries.StateActive, 0, 30, now)
	for _, id := range []string{"r-old", "r-fresh", "r-short", "r-active"} {
		e.put(t, id+"/a")
		e.put(t, id+"/b")
	}

	res, err := e.job.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Due != 3 || res.Purged != 2 || res.Skipped != 1 || res.Failed != 0 || res.Objects != 4 {
		t.Fatalf("result = %+v", res)
	}
	for id, wantState := range map[string]registries.State{
		"r-old": registries.StatePurged, "r-short": registries.StatePurged,
		"r-fresh": registries.StateRemoved, "r-active": registries.StateActive,
	} {
		if got := e.store.get(id); got.State != wantState {
			t.Errorf("%s state = %s, want %s", id, got.State, wantState)
		}
	}
	if e.has("r-old/a") || e.has("r-short/b") {
		t.Error("purged content survived")
	}
	if !e.has("r-fresh/a") || !e.has("r-active/a") {
		t.Error("content of a registry that is not due was deleted")
	}
	if got := e.store.get("r-old"); got.ContentDeletedAt == nil {
		t.Error("content_deleted_at not recorded")
	}

	// The retention boundary is inclusive and follows the clock.
	e.clock.Advance(20*day + time.Second)
	res, err = e.job.Run(context.Background())
	if err != nil || res.Purged != 1 || e.store.get("r-fresh").State != registries.StatePurged {
		t.Fatalf("after the clock moved: %+v, %v", res, err)
	}

	// Nothing is left, and a further run does nothing.
	res, err = e.job.Run(context.Background())
	if err != nil || res != (retention.Result{}) {
		t.Fatalf("idle run = %+v, %v", res, err)
	}
}

func TestRunAuditsEachPurge(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	e.store.add("r1", "t1", registries.StateRemoved, 31*day, 30, now)
	e.put(t, "r1/a")
	if _, err := e.job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.audit.events) != 1 {
		t.Fatalf("events = %+v", e.audit.events)
	}
	ev := e.audit.events[0]
	if ev.Action != audit.ActionRegistryRetentionPurge || ev.Actor != retention.Actor || ev.TenantID != "t1" ||
		!strings.Contains(ev.Detail, "registry_id=r1") || !strings.Contains(ev.Detail, "deleted_objects=1") ||
		!strings.Contains(ev.Detail, "resumed=false") {
		t.Fatalf("event = %+v", ev)
	}

	// A failing audit store does not undo or stop the purge.
	e.audit.err = errors.New("audit down")
	e.store.add("r2", "t1", registries.StateRemoved, 31*day, 30, now)
	res, err := e.job.Run(context.Background())
	if err != nil || res.Purged != 1 {
		t.Fatalf("run with failing audit: %+v, %v", res, err)
	}
}

func TestRunResumesAfterACrash(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	e.store.add("r1", "t1", registries.StateRemoved, 40*day, 30, now)
	e.put(t, "r1/a")
	e.content.failing["r1/"] = true

	// The mark succeeds, the content delete fails: the registry is
	// purged but unfinished.
	res, err := e.job.Run(context.Background())
	if err != nil || res.Failed != 1 || res.Purged != 0 {
		t.Fatalf("first run: %+v, %v", res, err)
	}
	got := e.store.get("r1")
	if got.State != registries.StatePurged || got.ContentDeletedAt != nil || !e.has("r1/a") {
		t.Fatalf("after a failed delete: %+v", got)
	}

	// Still failing: it is retried, not forgotten.
	if res, _ = e.job.Run(context.Background()); res.Failed != 1 {
		t.Fatalf("second run: %+v", res)
	}

	// Storage recovers; the next run finishes it and says it resumed.
	e.content.failing["r1/"] = false
	res, err = e.job.Run(context.Background())
	if err != nil || res.Purged != 1 || res.Resumed != 1 || res.Failed != 0 {
		t.Fatalf("recovery run: %+v, %v", res, err)
	}
	if e.has("r1/a") || e.store.get("r1").ContentDeletedAt == nil {
		t.Fatal("recovery run did not finish the purge")
	}
	if !strings.Contains(e.audit.events[len(e.audit.events)-1].Detail, "resumed=true") {
		t.Fatalf("audit = %+v", e.audit.events)
	}

	// Finished work is not repeated.
	callsBefore := e.content.calls["r1/"]
	if res, _ = e.job.Run(context.Background()); res.Due != 0 || e.content.calls["r1/"] != callsBefore {
		t.Fatalf("finished registry picked up again: %+v", res)
	}
}

func TestRunOneFailureDoesNotStopTheOthers(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	for _, id := range []string{"a", "b", "c"} {
		e.store.add(id, "t1", registries.StateRemoved, 40*day, 30, now)
		e.put(t, id+"/x")
	}
	e.content.failing["b/"] = true
	res, err := e.job.Run(context.Background())
	if err != nil || res.Purged != 2 || res.Failed != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if e.has("a/x") || e.has("c/x") || !e.has("b/x") {
		t.Fatal("wrong content deleted")
	}
}

func TestRunIsBounded(t *testing.T) {
	e := newEnv(t, 3)
	now := e.clock.Now()
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		e.store.add(id, "t1", registries.StateRemoved, 40*day, 30, now)
	}
	res, err := e.job.Run(context.Background())
	if err != nil || res.Due != 3 || res.Purged != 3 {
		t.Fatalf("first run: %+v, %v", res, err)
	}
	res, err = e.job.Run(context.Background())
	if err != nil || res.Due != 2 || res.Purged != 2 {
		t.Fatalf("second run: %+v, %v", res, err)
	}
}

func TestRunSkipsARegistryRestoredMeanwhile(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	e.store.add("r1", "t1", registries.StateRemoved, 40*day, 30, now)
	e.put(t, "r1/a")
	// The restore lands after the list and before the purge.
	src := &restoreAfterList{Source: e.store, restore: func() { e.store.restore("r1") }}
	e.job.Source = src
	res, err := e.job.Run(context.Background())
	if err != nil || res.Skipped != 1 || res.Purged != 0 || res.Failed != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if !e.has("r1/a") || e.store.get("r1").State != registries.StateActive {
		t.Fatal("a restored registry was purged")
	}
}

type restoreAfterList struct {
	retention.Source
	restore func()
}

func (r *restoreAfterList) ListPurgeDue(ctx context.Context, now time.Time, limit int) ([]registries.Registry, error) {
	out, err := r.Source.ListPurgeDue(ctx, now, limit)
	r.restore()
	return out, err
}

func TestRunListFailure(t *testing.T) {
	e := newEnv(t, 0)
	e.store.listErr = errors.New("db down")
	if _, err := e.job.Run(context.Background()); err == nil {
		t.Fatal("a failing work list must fail the run so it is retried")
	}
}

func TestRunStopsWhenContextEnds(t *testing.T) {
	e := newEnv(t, 0)
	now := e.clock.Now()
	e.store.add("a", "t1", registries.StateRemoved, 40*day, 30, now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.job.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if e.store.get("a").State != registries.StateRemoved {
		t.Fatal("work started after the context ended")
	}
}

func TestRunUnsupportedStorageChangesNothing(t *testing.T) {
	e := newEnv(t, 0)
	e.store.add("a", "t1", registries.StateRemoved, 40*day, 30, e.clock.Now())
	e.job.Purger = registries.Purger{
		Store:   e.store,
		Content: func(context.Context, string) (storage.Store, error) { return struct{ storage.Store }{}, nil },
	}
	res, err := e.job.Run(context.Background())
	if err != nil || res.Failed != 1 || e.store.get("a").State != registries.StateRemoved {
		t.Fatalf("result = %+v, %v, state %s", res, err, e.store.get("a").State)
	}
}

// The job takes no entitlement: nothing in its dependencies can refuse it.
func TestRunNeedsNoEntitlement(t *testing.T) {
	e := newEnv(t, 0)
	e.store.add("a", "t1", registries.StateRemoved, 40*day, 30, e.clock.Now())
	// A job built with only a source, a purger and a clock purges.
	job := &retention.Job{Source: e.store, Purger: e.job.Purger, Now: e.clock.Now}
	if res, err := job.Run(context.Background()); err != nil || res.Purged != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
}
