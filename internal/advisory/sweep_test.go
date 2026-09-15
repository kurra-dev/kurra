package advisory_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
)

// fakeCatalogReader is an in-memory catalog.Reader for Sweep tests —
// pre-split into pages so multi-page/cursor pagination is exercised
// deterministically. Only ListDistinctVersions is meaningful; the rest
// of catalog.Reader's methods exist purely to satisfy the interface and
// are never expected to be called by Sweep.
type fakeCatalogReader struct {
	mu      sync.Mutex
	pages   [][]catalog.DistinctVersion
	filters []catalog.DistinctVersionFilter
}

func (f *fakeCatalogReader) ListDistinctVersions(_ context.Context, ecosystem string, filter catalog.DistinctVersionFilter) (catalog.DistinctVersionPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filters = append(f.filters, filter)

	idx := 0
	if filter.Cursor != "" {
		n, err := strconv.Atoi(filter.Cursor)
		if err != nil {
			return catalog.DistinctVersionPage{}, fmt.Errorf("bad cursor %q: %w", filter.Cursor, err)
		}
		idx = n
	}
	if idx >= len(f.pages) {
		return catalog.DistinctVersionPage{}, nil
	}

	hasMore := idx+1 < len(f.pages)
	next := ""
	if hasMore {
		next = strconv.Itoa(idx + 1)
	}
	return catalog.DistinctVersionPage{Versions: f.pages[idx], NextCursor: next, HasMore: hasMore}, nil
}

func (f *fakeCatalogReader) List(context.Context, string, catalog.ListFilter) (catalog.Page, error) {
	panic("Sweep must never call List")
}

func (f *fakeCatalogReader) ListPackages(context.Context, string, catalog.ListFilter) (catalog.PackagePage, error) {
	panic("Sweep must never call ListPackages")
}

func (f *fakeCatalogReader) ListVersions(context.Context, string, string, string, catalog.ListFilter) (catalog.Page, error) {
	panic("Sweep must never call ListVersions")
}

func (f *fakeCatalogReader) ListTenantsForVersion(context.Context, string, string, string, catalog.DistinctVersionFilter) (catalog.TenantsForVersionPage, error) {
	panic("Sweep must never call ListTenantsForVersion")
}

func (f *fakeCatalogReader) Get(context.Context, string, string, string, string, string) (catalog.Record, error) {
	panic("Sweep must never call Get")
}

var _ catalog.Reader = (*fakeCatalogReader)(nil)

func TestSweep_WalksEveryPage(t *testing.T) {
	reader := &fakeCatalogReader{
		pages: [][]catalog.DistinctVersion{
			{{Name: "left-pad", Version: "1.3.0"}, {Name: "lodash", Version: "4.17.4"}},
			{{Name: "chalk", Version: "5.3.0"}},
			{{Name: "express", Version: "4.19.2"}},
		},
	}

	store := newFakeStore()
	var resolvedPairs [][]advisory.NameVersion
	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		batch := make([]advisory.NameVersion, len(pairs))
		copy(batch, pairs)
		resolvedPairs = append(resolvedPairs, batch)
		out := make(map[advisory.NameVersion]json.RawMessage, len(pairs))
		for _, p := range pairs {
			out[p] = advisoryArray()
		}
		return out, nil
	})
	resolver := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	if err := advisory.Sweep(context.Background(), reader, resolver); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if len(reader.filters) != 3 {
		t.Fatalf("expected 3 ListDistinctVersions calls (one per page), got %d: %+v", len(reader.filters), reader.filters)
	}
	if reader.filters[0].Cursor != "" {
		t.Fatalf("expected first call to use an empty cursor, got %q", reader.filters[0].Cursor)
	}
	if reader.filters[1].Cursor != "1" || reader.filters[2].Cursor != "2" {
		t.Fatalf("expected cursors to chain from each page's NextCursor, got %+v", reader.filters)
	}

	// Every page's pairs should have reached Resolve — since each page
	// here fits well under Resolver's default batch size, expect one
	// Resolve→FetchBatch call per page.
	if fetch.callCount() != 3 {
		t.Fatalf("expected 3 fetch calls (one per page), got %d", fetch.callCount())
	}

	wantPairs := map[advisory.NameVersion]bool{
		{Name: "left-pad", Version: "1.3.0"}: true,
		{Name: "lodash", Version: "4.17.4"}:  true,
		{Name: "chalk", Version: "5.3.0"}:    true,
		{Name: "express", Version: "4.19.2"}: true,
	}
	got := map[advisory.NameVersion]bool{}
	for _, batch := range resolvedPairs {
		for _, p := range batch {
			got[p] = true
		}
	}
	if len(got) != len(wantPairs) {
		t.Fatalf("expected %d distinct resolved pairs, got %d: %+v", len(wantPairs), len(got), got)
	}
	for p := range wantPairs {
		if !got[p] {
			t.Fatalf("expected pair %+v to have been resolved, wasn't", p)
		}
	}

	// Every swept pair should now be cached in Store.
	for p := range wantPairs {
		if _, ok, _ := store.Get(context.Background(), advisory.EcosystemNPM, p.Name, p.Version); !ok {
			t.Fatalf("expected %+v to be cached in Store after sweep", p)
		}
	}
}

func TestSweep_EmptyCatalogNeverFetches(t *testing.T) {
	reader := &fakeCatalogReader{pages: [][]catalog.DistinctVersion{{}}}

	store := newFakeStore()
	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		t.Fatalf("unexpected fetch call for %v", pairs)
		return nil, nil
	})
	resolver := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	if err := advisory.Sweep(context.Background(), reader, resolver); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if fetch.callCount() != 0 {
		t.Fatalf("expected 0 fetch calls for an empty catalog, got %d", fetch.callCount())
	}
}

// TestSweep_FiresOnChangeForChangedPairs confirms Sweep is a real caller
// of Resolver.Resolve — wiring a live OnChange hook through a Sweep run
// fires exactly for the pairs the fake fetch reports as changed, proving
// Sweep doesn't bypass or reimplement any of Resolver's own
// cache/OnChange logic.
func TestSweep_FiresOnChangeForChangedPairs(t *testing.T) {
	reader := &fakeCatalogReader{
		pages: [][]catalog.DistinctVersion{
			{{Name: "left-pad", Version: "1.3.0"}, {Name: "lodash", Version: "4.17.4"}},
		},
	}

	store := newFakeStore()
	ctx := context.Background()
	// left-pad already has a stale, clean cached row; lodash has nothing
	// cached yet.
	_ = store.Set(ctx, advisory.EcosystemNPM, "left-pad", "1.3.0", advisoryArray(), time.Now().Add(-2*time.Hour))

	fetch := newCountingFetch(func(_ context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		out := make(map[advisory.NameVersion]json.RawMessage, len(pairs))
		for _, p := range pairs {
			if p.Name == "left-pad" {
				out[p] = advisoryArray(42) // newly disclosed CVE — a real change
			} else {
				out[p] = advisoryArray() // lodash: still clean, but newly cached
			}
		}
		return out, nil
	})
	resolver := advisory.NewResolver(store, time.Hour, fetch.Fetch)

	var changed []advisory.NameVersion
	resolver.OnChange = func(_ context.Context, _ string, nv advisory.NameVersion, _ bool, _, _ json.RawMessage) {
		changed = append(changed, nv)
	}

	if err := advisory.Sweep(ctx, reader, resolver); err != nil {
		t.Fatalf("Sweep: %v", err)
	}

	if len(changed) != 2 {
		t.Fatalf("expected OnChange for both left-pad (new advisory) and lodash (newly cached), got %d: %+v", len(changed), changed)
	}
}

func TestSweep_KindIsStable(t *testing.T) {
	if got := (advisory.SweepArgs{}).Kind(); got != "npm.advisory_sweep" {
		t.Fatalf("SweepArgs.Kind() = %q, want %q", got, "npm.advisory_sweep")
	}
}
