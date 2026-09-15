package advisory_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
)

// fakeStore is an in-memory advisory.Store for tests.
type fakeStore struct {
	mu   sync.Mutex
	rows map[string]advisory.Entry
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: make(map[string]advisory.Entry)}
}

func (s *fakeStore) key(ecosystem, name, version string) string {
	return ecosystem + "|" + name + "|" + version
}

func (s *fakeStore) Get(_ context.Context, ecosystem, name, version string) (advisory.Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.rows[s.key(ecosystem, name, version)]
	return e, ok, nil
}

func (s *fakeStore) Set(_ context.Context, ecosystem, name, version string, advisories json.RawMessage, checkedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[s.key(ecosystem, name, version)] = advisory.Entry{Advisories: advisories, CheckedAt: checkedAt}
	return nil
}

// countingFetch wraps a fetch function, counting calls and recording the
// pairs each call received.
type countingFetch struct {
	mu      sync.Mutex
	calls   int
	batches [][]advisory.NameVersion
	fetchFn func(ctx context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error)
}

func newCountingFetch(fn func(ctx context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error)) *countingFetch {
	return &countingFetch{fetchFn: fn}
}

func (c *countingFetch) Fetch(ctx context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
	c.mu.Lock()
	c.calls++
	batch := make([]advisory.NameVersion, len(pairs))
	copy(batch, pairs)
	c.batches = append(c.batches, batch)
	c.mu.Unlock()
	return c.fetchFn(ctx, pairs)
}

func (c *countingFetch) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func advisoryArray(ids ...int) json.RawMessage {
	if len(ids) == 0 {
		return json.RawMessage(`[]`)
	}
	var sb []byte
	sb = append(sb, '[')
	for i, id := range ids {
		if i > 0 {
			sb = append(sb, ',')
		}
		sb = append(sb, []byte(fmt.Sprintf(`{"id":%d,"severity":"high"}`, id))...)
	}
	sb = append(sb, ']')
	return json.RawMessage(sb)
}

func TestResolver_CacheHitSkipsFetch(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	_ = store.Set(ctx, advisory.EcosystemNPM, "lodash", "4.17.4", advisoryArray(1), time.Now())

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		t.Fatalf("unexpected fetch call for %v", pairs)
		return nil, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	results, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if fetch.callCount() != 0 {
		t.Fatalf("expected 0 fetch calls, got %d", fetch.callCount())
	}
	if got := string(results[advisory.NameVersion{Name: "lodash", Version: "4.17.4"}]); got != string(advisoryArray(1)) {
		t.Fatalf("unexpected result: %s", got)
	}
}

func TestResolver_StaleEntryRefetches(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	// checked_at far enough in the past to be outside a 1-hour TTL.
	_ = store.Set(ctx, advisory.EcosystemNPM, "lodash", "4.17.4", advisoryArray(1), time.Now().Add(-2*time.Hour))

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "4.17.4"}: advisoryArray(1, 2),
		}, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	results, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", fetch.callCount())
	}
	if got := string(results[advisory.NameVersion{Name: "lodash", Version: "4.17.4"}]); got != string(advisoryArray(1, 2)) {
		t.Fatalf("unexpected result: %s", got)
	}

	// The refreshed row should now be cached — a second Resolve call
	// within the TTL makes zero further fetch calls.
	results2, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil)
	if err != nil {
		t.Fatalf("Resolve (2nd): %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected still 1 fetch call after 2nd Resolve, got %d", fetch.callCount())
	}
	if got := string(results2[advisory.NameVersion{Name: "lodash", Version: "4.17.4"}]); got != string(advisoryArray(1, 2)) {
		t.Fatalf("unexpected 2nd result: %s", got)
	}
}

func TestResolver_PartialHitBatchesOnlyMisses(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	_ = store.Set(ctx, advisory.EcosystemNPM, "left-pad", "1.3.0", advisoryArray(), time.Now())

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		if len(pairs) != 1 || pairs[0].Name != "lodash" {
			t.Fatalf("expected exactly the lodash miss, got %v", pairs)
		}
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "4.17.4"}: advisoryArray(1),
		}, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	pairs := []advisory.NameVersion{
		{Name: "left-pad", Version: "1.3.0"},
		{Name: "lodash", Version: "4.17.4"},
	}
	results, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", fetch.callCount())
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
}

func TestResolver_RangePairAlwaysFetchesNeverCached(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "^4.0.0"}: advisoryArray(9),
		}, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	passthrough := []advisory.NameVersion{{Name: "lodash", Version: "^4.0.0"}}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, nil, passthrough); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 fetch call, got %d", fetch.callCount())
	}
	if _, ok, _ := store.Get(ctx, advisory.EcosystemNPM, "lodash", "^4.0.0"); ok {
		t.Fatalf("range pair must never be written to Store")
	}

	// Calling again must always re-fetch — a range pair is never served
	// from cache, even though Get was never populated for it.
	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, nil, passthrough); err != nil {
		t.Fatalf("Resolve (2nd): %v", err)
	}
	if fetch.callCount() != 2 {
		t.Fatalf("expected 2 fetch calls after 2nd Resolve, got %d", fetch.callCount())
	}
}

func TestResolver_ChunksLargeMissSet(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage, len(pairs))
		for _, p := range pairs {
			out[p] = advisoryArray()
		}
		return out, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.BatchSize = 10

	var pairs []advisory.NameVersion
	for i := 0; i < 25; i++ {
		pairs = append(pairs, advisory.NameVersion{Name: fmt.Sprintf("pkg%d", i), Version: "1.0.0"})
	}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, pairs, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	// 25 pairs at batch size 10 → 3 calls (10, 10, 5).
	if fetch.callCount() != 3 {
		t.Fatalf("expected 3 fetch calls, got %d", fetch.callCount())
	}
	for i, batch := range fetch.batches {
		if i < 2 && len(batch) != 10 {
			t.Fatalf("batch %d: expected 10 pairs, got %d", i, len(batch))
		}
		if i == 2 && len(batch) != 5 {
			t.Fatalf("batch %d: expected 5 pairs, got %d", i, len(batch))
		}
	}
}

func TestResolver_EmptyRequestNeverFetches(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		t.Fatalf("unexpected fetch call for %v", pairs)
		return nil, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	results, err := r.Resolve(ctx, advisory.EcosystemNPM, nil, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected 0 results, got %d", len(results))
	}
}
