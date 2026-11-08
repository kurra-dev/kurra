package osvingest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

type recordingListener struct {
	mu    sync.Mutex
	calls [][]osv.PackageKey
}

func (l *recordingListener) OSVChanged(_ context.Context, keys []osv.PackageKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, keys)
}

func (l *recordingListener) keys() []osv.PackageKey {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []osv.PackageKey
	for _, c := range l.calls {
		out = append(out, c...)
	}
	return out
}

func affectedJSON(id string, modified time.Time, withdrawn bool, pkgs ...[2]string) string {
	var affected []string
	for _, p := range pkgs {
		affected = append(affected, fmt.Sprintf(`{"package":{"ecosystem":%q,"name":%q}}`, p[0], p[1]))
	}
	w := ""
	if withdrawn {
		w = fmt.Sprintf(`,"withdrawn":%q`, modified.Format(time.RFC3339))
	}
	return fmt.Sprintf(`{"id":%q,"modified":%q%s,"affected":[%s]}`, id, modified.Format(time.RFC3339), w, strings.Join(affected, ","))
}

// A bootstrap tells the listener every package its records name, normalized
// the way a lookup matches them, a withdrawn record's included.
func TestIngestZipEntries_TellsListenerWhatChanged(t *testing.T) {
	zr := buildZip(t, map[string]string{
		"DSA-1.json":   affectedJSON("DSA-1", base, false, [2]string{"Debian:12", "openssl"}, [2]string{"Debian:11", "openssl"}),
		"PYSEC-1.json": affectedJSON("PYSEC-1", base, true, [2]string{"PyPI", "Foo_Bar"}),
		"WOLFI-1.json": affectedJSON("WOLFI-1", base, false, [2]string{"Wolfi", "glibc"}),
		"EMPTY-1.json": affectedJSON("EMPTY-1", base, false),
	})
	l := &recordingListener{}
	if _, err := ingestZipEntries(context.Background(), zr, newFakeStore(), l, "Debian"); err != nil {
		t.Fatal(err)
	}
	got := l.keys()
	slices.SortFunc(got, func(a, b osv.PackageKey) int {
		return cmp.Or(cmp.Compare(a.Family, b.Family), cmp.Compare(a.Release, b.Release), cmp.Compare(a.LookupName, b.LookupName))
	})
	want := []osv.PackageKey{
		{Family: "Debian", Release: "11", LookupName: "openssl"},
		{Family: "Debian", Release: "12", LookupName: "openssl"},
		{Family: "PyPI", LookupName: "foo-bar"},
		{Family: "Wolfi", LookupName: "glibc"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
}

// The listener hears once per written batch, never for records that failed
// to write, and never when a batch named no packages.
func TestBatcher_ListenerPerCommittedBatch(t *testing.T) {
	ctx := context.Background()
	l := &recordingListener{}
	store := newFakeStore()
	b := &batcher{store: store, changes: l}
	for i := range batchRecords + 1 {
		id := fmt.Sprintf("GHSA-%d", i)
		if err := b.add(ctx, mustParse(t, affectedJSON(id, base, false, [2]string{"npm", "left-pad"}))); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.flush(ctx); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 2 {
		t.Fatalf("listener called %d times, want once per batch (2)", len(l.calls))
	}
	if want := []osv.PackageKey{{Family: "npm", LookupName: "left-pad"}}; !slices.Equal(l.calls[0], want) {
		t.Errorf("first batch keys = %v, want %v deduplicated", l.calls[0], want)
	}

	l = &recordingListener{}
	b = &batcher{store: store, changes: l}
	if err := b.add(ctx, mustParse(t, affectedJSON("NONE-1", base, false))); err != nil {
		t.Fatal(err)
	}
	if err := b.flush(ctx); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 0 {
		t.Errorf("listener called for a batch naming no packages: %v", l.calls)
	}

	failing := newFakeStore()
	failing.upsertErr = errors.New("db down")
	b = &batcher{store: failing, changes: l}
	if err := b.add(ctx, mustParse(t, affectedJSON("GHSA-X", base, false, [2]string{"npm", "x"}))); err != nil {
		t.Fatal(err)
	}
	if err := b.flush(ctx); err == nil {
		t.Fatal("flush swallowed the store error")
	}
	if len(l.calls) != 0 {
		t.Errorf("listener called for a batch that failed to write: %v", l.calls)
	}
}

func mustParse(t *testing.T, raw string) osv.Vulnerability {
	t.Helper()
	v, err := osv.ParseVulnerability([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A delta sync tells the listener about the records it fetched, and nothing
// when the change list is empty.
func TestDelta_TellsListenerWhatChanged(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = syncedState(base)
	bucket := newFakeBucket()
	t1 := base.Add(time.Hour)
	bucket.put("npm/modified_id.csv", csvRow(t1, "GHSA-1"))
	bucket.put("npm/GHSA-1.json", affectedJSON("GHSA-1", t1, false, [2]string{"npm", "@scope/pkg"}))
	l := &recordingListener{}
	w := &DeltaSyncWorker{Store: store, Changes: l, httpClient: bucket.client()}
	if err := w.Work(context.Background(), deltaJob("npm")); err != nil {
		t.Fatal(err)
	}
	if want := []osv.PackageKey{{Family: "npm", LookupName: "@scope/pkg"}}; !slices.Equal(l.keys(), want) {
		t.Errorf("keys = %v, want %v", l.keys(), want)
	}

	l = &recordingListener{}
	w.Changes = l
	if err := w.Work(context.Background(), deltaJob("npm")); err != nil {
		t.Fatal(err)
	}
	if len(l.calls) != 0 {
		t.Errorf("listener called with nothing new: %v", l.calls)
	}
}
