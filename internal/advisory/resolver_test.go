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

func (s *fakeStore) Delete(_ context.Context, ecosystem, name string, versions []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range versions {
		delete(s.rows, s.key(ecosystem, name, v))
	}
	return nil
}

// ListForTenant isn't exercised by Resolver's own tests — see
// postgres_test.go for real coverage of this method.
func (s *fakeStore) ListForTenant(context.Context, string, advisory.TenantAdvisoryFilter) (advisory.TenantAdvisoryPage, error) {
	return advisory.TenantAdvisoryPage{}, nil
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

// TestResolver_ColdMissPopulatesStoreAndIsServedFromCacheAfter covers the
// "never seen this pair before" case specifically — distinct from
// TestResolver_StaleEntryRefetches, which starts from an existing (just
// expired) row. A pair with no Store row at all must still: fetch
// exactly once, write the fetched result back to Store (not just return
// it), and be served straight from that new row on the very next
// Resolve call for the same pair, with no second fetch.
func TestResolver_ColdMissPopulatesStoreAndIsServedFromCacheAfter(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	pair := advisory.NameVersion{Name: "left-pad", Version: "1.3.0"}
	if _, ok, _ := store.Get(ctx, advisory.EcosystemNPM, pair.Name, pair.Version); ok {
		t.Fatalf("precondition: pair must not be cached before the first Resolve")
	}

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{pair: advisoryArray(1)}, nil
	})

	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	results, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{pair}, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected 1 fetch call on cold miss, got %d", fetch.callCount())
	}
	if got := string(results[pair]); got != string(advisoryArray(1)) {
		t.Fatalf("unexpected result: %s", got)
	}

	entry, ok, err := store.Get(ctx, advisory.EcosystemNPM, pair.Name, pair.Version)
	if err != nil {
		t.Fatalf("store.Get after Resolve: %v", err)
	}
	if !ok {
		t.Fatalf("cold miss must populate Store, but no row exists after Resolve")
	}
	if got := string(entry.Advisories); got != string(advisoryArray(1)) {
		t.Fatalf("stored advisories = %s, want %s", got, advisoryArray(1))
	}
	if entry.CheckedAt.IsZero() {
		t.Fatalf("stored entry has a zero CheckedAt")
	}

	// A genuine repeat within TTL: served straight from the row the first
	// call just wrote, no second upstream fetch.
	results2, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{pair}, nil)
	if err != nil {
		t.Fatalf("Resolve (2nd): %v", err)
	}
	if fetch.callCount() != 1 {
		t.Fatalf("expected still 1 fetch call after 2nd Resolve, got %d", fetch.callCount())
	}
	if got := string(results2[pair]); got != string(advisoryArray(1)) {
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

// onChangeCall records one Resolver.OnChange invocation.
type onChangeCall struct {
	ecosystem                    string
	nv                           advisory.NameVersion
	hadOld                       bool
	oldAdvisories, newAdvisories json.RawMessage
}

func TestResolver_OnChange_FiresOnGenuineChange(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	_ = store.Set(ctx, advisory.EcosystemNPM, "lodash", "4.17.4", advisoryArray(1), time.Now().Add(-2*time.Hour))

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "4.17.4"}: advisoryArray(1, 2),
		}, nil
	})

	var calls []onChangeCall
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.OnChange = func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		calls = append(calls, onChangeCall{ecosystem, nv, hadOld, oldAdvisories, newAdvisories})
	}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(calls) != 1 {
		t.Fatalf("expected 1 OnChange call, got %d: %+v", len(calls), calls)
	}
	c := calls[0]
	if !c.hadOld {
		t.Fatalf("expected hadOld=true, got false")
	}
	if string(c.oldAdvisories) != string(advisoryArray(1)) {
		t.Fatalf("unexpected oldAdvisories: %s", c.oldAdvisories)
	}
	if string(c.newAdvisories) != string(advisoryArray(1, 2)) {
		t.Fatalf("unexpected newAdvisories: %s", c.newAdvisories)
	}
	if c.nv != (advisory.NameVersion{Name: "lodash", Version: "4.17.4"}) {
		t.Fatalf("unexpected NameVersion: %+v", c.nv)
	}
}

func TestResolver_OnChange_FiresWhenNothingCachedBefore(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "4.17.4"}: advisoryArray(1),
		}, nil
	})

	var calls []onChangeCall
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.OnChange = func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		calls = append(calls, onChangeCall{ecosystem, nv, hadOld, oldAdvisories, newAdvisories})
	}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(calls) != 1 {
		t.Fatalf("expected 1 OnChange call, got %d: %+v", len(calls), calls)
	}
	if calls[0].hadOld {
		t.Fatalf("expected hadOld=false for a never-before-cached pair")
	}
	if calls[0].oldAdvisories != nil {
		t.Fatalf("expected nil oldAdvisories, got %s", calls[0].oldAdvisories)
	}
}

// TestResolver_OnChange_SkipsSemanticallyIdenticalReorder confirms
// advisoriesEqual's documented guarantee: a fresh fetch that returns the
// same advisories with reordered object keys and reordered array
// elements is NOT treated as a change. This is the one comparison
// guarantee Resolver actually makes — see advisoriesEqual's doc for what
// it does and doesn't cover.
func TestResolver_OnChange_SkipsSemanticallyIdenticalReorder(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	// Two advisories, id 1 and id 2, with each object's keys in a
	// different order than the "old" cached value, and the two array
	// elements swapped.
	oldValue := json.RawMessage(`[{"id":1,"severity":"high"},{"id":2,"severity":"low"}]`)
	newValue := json.RawMessage(`[{"severity":"low","id":2},{"severity":"high","id":1}]`)

	_ = store.Set(ctx, advisory.EcosystemNPM, "lodash", "4.17.4", oldValue, time.Now().Add(-2*time.Hour))

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "4.17.4"}: newValue,
		}, nil
	})

	var calls []onChangeCall
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.OnChange = func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		calls = append(calls, onChangeCall{ecosystem, nv, hadOld, oldAdvisories, newAdvisories})
	}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(calls) != 0 {
		t.Fatalf("expected 0 OnChange calls for a reordered-but-identical fetch, got %d: %+v", len(calls), calls)
	}
}

func TestResolver_OnChange_NoFetchNoCall(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	_ = store.Set(ctx, advisory.EcosystemNPM, "lodash", "4.17.4", advisoryArray(1), time.Now())

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		t.Fatalf("unexpected fetch call for %v", pairs)
		return nil, nil
	})

	var calls []onChangeCall
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.OnChange = func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		calls = append(calls, onChangeCall{ecosystem, nv, hadOld, oldAdvisories, newAdvisories})
	}

	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, []advisory.NameVersion{{Name: "lodash", Version: "4.17.4"}}, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected 0 OnChange calls on a cache hit, got %d: %+v", len(calls), calls)
	}
}

func TestResolver_OnChange_NotCalledForPassthrough(t *testing.T) {
	store := newFakeStore()
	ctx := context.Background()

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{
			{Name: "lodash", Version: "^4.0.0"}: advisoryArray(9),
		}, nil
	})

	var calls []onChangeCall
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)
	r.OnChange = func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		calls = append(calls, onChangeCall{ecosystem, nv, hadOld, oldAdvisories, newAdvisories})
	}

	passthrough := []advisory.NameVersion{{Name: "lodash", Version: "^4.0.0"}}
	if _, err := r.Resolve(ctx, advisory.EcosystemNPM, nil, passthrough); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected 0 OnChange calls for a passthrough pair (never cache-written), got %d: %+v", len(calls), calls)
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

// gatedStore signals every Get so a test can tell when each concurrent
// Resolve has looked the pair up.
type gatedStore struct {
	*fakeStore
	gets chan struct{}
}

func (s *gatedStore) Get(ctx context.Context, ecosystem, name, version string) (advisory.Entry, bool, error) {
	e, ok, err := s.fakeStore.Get(ctx, ecosystem, name, version)
	s.gets <- struct{}{}
	return e, ok, err
}

func TestResolver_ConcurrentResolvesOfOnePairFetchOnce(t *testing.T) {
	const callers = 8
	store := &gatedStore{fakeStore: newFakeStore(), gets: make(chan struct{}, callers)}
	release := make(chan struct{})
	nv := advisory.NameVersion{Name: "lodash", Version: "4.17.4"}

	fetch := newCountingFetch(func(ctx context.Context, _ []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return map[advisory.NameVersion]json.RawMessage{nv: advisoryArray(1)}, nil
	})
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	var wg sync.WaitGroup
	got := make([]json.RawMessage, callers)
	errs := make([]error, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.Resolve(context.Background(), advisory.EcosystemNPM, []advisory.NameVersion{nv}, nil)
			errs[i], got[i] = err, res[nv]
		}()
	}
	for range callers {
		<-store.gets
	}
	// Every caller has missed the cache; give the last ones time to reach the
	// in-flight check before the leader's fetch is allowed to finish.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if string(got[i]) != string(advisoryArray(1)) {
			t.Fatalf("caller %d got %s", i, got[i])
		}
	}
	if n := fetch.callCount(); n != 1 {
		t.Fatalf("%d concurrent resolves of one pair made %d upstream calls, want 1", callers, n)
	}
}

func TestResolver_ConcurrentResolvesOfDifferentPairsAreNotCoalesced(t *testing.T) {
	fetch := newCountingFetch(func(context.Context, []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		return map[advisory.NameVersion]json.RawMessage{}, nil
	})
	r := advisory.NewResolver(newFakeStore(), time.Hour, fetch.Fetch)

	var wg sync.WaitGroup
	for _, v := range []string{"1.0.0", "1.0.1", "1.0.2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Resolve(context.Background(), advisory.EcosystemNPM, []advisory.NameVersion{{Name: "a", Version: v}}, nil); err != nil {
				t.Errorf("Resolve %s: %v", v, err)
			}
		}()
	}
	wg.Wait()
	if n := fetch.callCount(); n != 3 {
		t.Fatalf("3 different pairs made %d upstream calls, want 3", n)
	}
}

func TestResolver_WaiterFetchesItselfWhenTheLeaderFails(t *testing.T) {
	store := &gatedStore{fakeStore: newFakeStore(), gets: make(chan struct{}, 2)}
	release := make(chan struct{})
	nv := advisory.NameVersion{Name: "lodash", Version: "4.17.4"}

	var first sync.Once
	fetch := newCountingFetch(func(context.Context, []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		failing := false
		first.Do(func() { failing = true })
		if failing {
			<-release
			return nil, fmt.Errorf("upstream down")
		}
		return map[advisory.NameVersion]json.RawMessage{nv: advisoryArray(1)}, nil
	})
	r := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	got := make([]json.RawMessage, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.Resolve(context.Background(), advisory.EcosystemNPM, []advisory.NameVersion{nv}, nil)
			errs[i], got[i] = err, res[nv]
		}()
	}
	<-store.gets
	<-store.gets
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	failures := 0
	for i := range 2 {
		if errs[i] != nil {
			failures++
			continue
		}
		if string(got[i]) != string(advisoryArray(1)) {
			t.Fatalf("caller %d got %s", i, got[i])
		}
	}
	if failures != 1 {
		t.Fatalf("%d callers failed, want only the leader's (errs=%v)", failures, errs)
	}
	if n := fetch.callCount(); n != 2 {
		t.Fatalf("%d upstream calls, want 2 (the failed leader's and the waiter's own)", n)
	}
}
