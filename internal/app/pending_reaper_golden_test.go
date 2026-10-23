package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/pendingreaper/pendingreapertest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

const goldenPath = "testdata/pending_reaper.golden.json"

// Every pending-claim reaper's observable behaviour is pinned as strings in
// testdata/pending_reaper.golden.json: its River kind and schedule, its
// counter (meter, name, description, values by result), its log lines with
// their attributes, its audit events, and what it did to the blob store. The
// golden file was recorded from the per-ecosystem reaper packages before the
// shared job replaced them, and is changed only deliberately, by hand.

// outcome is what the fake store does when the job reaps a claim.
type outcome string

const (
	reaps  outcome = "reap"
	skips  outcome = "skip"
	failsE outcome = "error"
)

type claimOutcome struct {
	id      string
	outcome outcome
}

type scenario struct {
	name   string
	claims []claimOutcome
	// listErr[i] fails source i's listing.
	listErr    [2]error
	auditErr   error
	nilAuditor bool
	// cancelOnList cancels the run's context while the first source lists.
	cancelOnList bool
	// grace and batch are zero to take the job's defaults.
	grace time.Duration
	batch int
}

var scenarios = []scenario{
	{name: "mixed", claims: []claimOutcome{{"a", reaps}, {"b", reaps}, {"c", skips}, {"d", failsE}}, grace: 20 * time.Minute, batch: 7},
	{name: "defaults", claims: []claimOutcome{{"a", reaps}}},
	{name: "list_error", listErr: [2]error{errors.New("list down")}},
	{name: "audit_error", claims: []claimOutcome{{"a", reaps}}, auditErr: errors.New("audit down")},
	{name: "nil_auditor", claims: []claimOutcome{{"a", reaps}}, nilAuditor: true},
	{name: "cancelled", claims: []claimOutcome{{"a", reaps}, {"b", reaps}}, cancelOnList: true},
	{name: "second_source_list_error", claims: []claimOutcome{{"a", reaps}}, listErr: [2]error{nil, errors.New("provider list down")}},
}

// env is what a driver needs to run one scenario. The fixed clock and the
// claim times make every recorded string reproducible.
type env struct {
	sc      scenario
	obs     *pendingreapertest.Observer
	now     time.Time
	since   time.Time
	cancel  context.CancelFunc
	content registries.ContentResolver
	// deleted lists "<tenant>:<key>" for every blob the run deleted.
	deleted []string
	cutoffs []string
	limits  []int
}

func (e *env) outcomeOf(id string) outcome {
	for _, c := range e.sc.claims {
		if c.id == id {
			return c.outcome
		}
	}
	return reaps
}

// fakeStale is a store listing fixed claims. C is the store's claim type and
// D its blob-delete callback type; call invokes that callback.
type fakeStale[C, D any] struct {
	e      *env
	source int
	claims []C
	idOf   func(C) string
	call   func(d D, ctx context.Context, c C) error
}

func (f *fakeStale[C, D]) ListStalePending(_ context.Context, cutoff time.Time, limit int) ([]C, error) {
	f.e.cutoffs = append(f.e.cutoffs, cutoff.Sub(f.e.now).String())
	f.e.limits = append(f.e.limits, limit)
	if err := f.e.sc.listErr[f.source]; err != nil {
		return nil, err
	}
	if f.e.sc.cancelOnList {
		f.e.cancel()
	}
	return f.claims, nil
}

func (f *fakeStale[C, D]) ReapPending(ctx context.Context, c C, _ time.Time, d D) (bool, error) {
	switch f.e.outcomeOf(f.idOf(c)) {
	case failsE:
		return false, errors.New("db down")
	case skips:
		return false, nil
	}
	return true, f.call(d, ctx, c)
}

// recordingBlobs is a storage.Store that records deletes.
type recordingBlobs struct {
	storage.Store
	tenant  string
	deleted *[]string
}

func (r recordingBlobs) Delete(_ context.Context, key string) error {
	*r.deleted = append(*r.deleted, r.tenant+":"+key)
	return nil
}

// counts is a run's Result, whichever package's type it was.
type counts struct{ Stale, Reaped, Skipped, Failed int }

// driver runs one ecosystem's reaper: the retired per-ecosystem package or
// the shared job over that ecosystem's adapter.
type driver struct {
	// register registers the reaper on reg as the application does.
	register func(reg *jobqueue.Registry, interval time.Duration)
	// run builds the reaper over fake stores listing stale claims made by the
	// scenario and runs it once.
	run func(ctx context.Context, e *env) (counts, error)
}

type registration struct {
	Kind        string `json:"kind"`
	Queue       string `json:"queue"`
	MaxAttempts int    `json:"max_attempts"`
	Interval    string `json:"interval"`
}

type scenarioRecord struct {
	Result  counts                     `json:"result"`
	Err     string                     `json:"err"`
	Counter *pendingreapertest.Counter `json:"counter"`
	Logs    []pendingreapertest.Log    `json:"logs"`
	Events  []pendingreapertest.Event  `json:"events"`
	Deleted []string                   `json:"deleted"`
	Cutoffs []string                   `json:"cutoffs"`
	Limits  []int                      `json:"limits"`
}

type ecosystemRecord struct {
	Registration registration              `json:"registration"`
	Scenarios    map[string]scenarioRecord `json:"scenarios"`
}

func record(t *testing.T, d driver) ecosystemRecord {
	t.Helper()
	reg := jobqueue.NewRegistry()
	d.register(reg, 7*time.Minute)
	kinds, periodic := reg.Kinds(), reg.Periodic()
	if len(kinds) != 1 || len(periodic) != 1 {
		t.Fatalf("registered %d kinds and %d periodic jobs, want 1 and 1", len(kinds), len(periodic))
	}
	rec := ecosystemRecord{
		Registration: registration{
			Kind: kinds[0].Kind, Queue: kinds[0].Queue, Interval: periodic[0].Interval.String(),
			MaxAttempts: periodic[0].Args().(river.JobArgsWithInsertOpts).InsertOpts().MaxAttempts,
		},
		Scenarios: map[string]scenarioRecord{},
	}
	for _, sc := range scenarios {
		rec.Scenarios[sc.name] = runScenario(t, d, sc)
	}
	return rec
}

func runScenario(t *testing.T, d driver, sc scenario) scenarioRecord {
	t.Helper()
	obs := pendingreapertest.New(t)
	obs.AuditErr = sc.auditErr
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := &env{
		sc: sc, obs: obs, cancel: cancel,
		now:   time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC),
		since: time.Date(2026, 10, 2, 23, 0, 0, 0, time.FixedZone("NZDT", 13*3600)),
	}
	e.content = func(_ context.Context, tenantID string) (storage.Store, error) {
		return recordingBlobs{tenant: tenantID, deleted: &e.deleted}, nil
	}
	res, err := d.run(ctx, e)
	r := scenarioRecord{Result: res, Logs: obs.Logs(), Events: obs.Events(), Deleted: orEmpty(e.deleted), Cutoffs: orEmpty(e.cutoffs), Limits: e.limits}
	if err != nil {
		r.Err = err.Error()
	}
	if c, ok := obs.Counter(t); ok {
		r.Counter = &c
	}
	if r.Events == nil {
		r.Events = []pendingreapertest.Event{}
	}
	return r
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// TestPendingReaperGolden runs every ecosystem's reaper over the same
// scenarios and requires the recorded output to equal the golden file. The
// file is never regenerated from the current code.
func TestPendingReaperGolden(t *testing.T) {
	disk, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]ecosystemRecord
	if err := json.Unmarshal(disk, &want); err != nil {
		t.Fatal(err)
	}
	drivers := newDrivers()
	if got, exp := slices.Sorted(maps.Keys(drivers)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, exp) {
		t.Fatalf("drivers cover %v, golden file records %v", got, exp)
	}
	for _, name := range slices.Sorted(maps.Keys(drivers)) {
		t.Run(name, func(t *testing.T) {
			got, _ := json.MarshalIndent(record(t, drivers[name]), "", "  ")
			exp, _ := json.MarshalIndent(want[name], "", "  ")
			if string(got) != string(exp) {
				t.Errorf("output differs from %s\n--- got\n%s\n--- golden\n%s", goldenPath, got, exp)
			}
		})
	}
}

// claimsFor makes one claim per scenario claim with mk.
func claimsFor[C any](e *env, mk func(id string) C) []C {
	var out []C
	for _, c := range e.sc.claims {
		out = append(out, mk(c.id))
	}
	return out
}

// ownKeys is the delete a store makes for a claim it reaps: one object the
// claim alone owns.
func ownKeys[C any](idOf func(C) string) func(keysDeleter, context.Context, C) error {
	return func(d keysDeleter, ctx context.Context, c C) error {
		return d(ctx, []string{"r1/own-" + idOf(c)})
	}
}

func keysStore[C any](e *env, source int, claims []C, idOf func(C) string) *fakeStale[C, keysDeleter] {
	return &fakeStale[C, keysDeleter]{e: e, source: source, claims: claims, idOf: idOf, call: ownKeys(idOf)}
}
