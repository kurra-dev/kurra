package cacheprune

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type fakeFile struct {
	tenant, key, path, ecosystem string
	accessed                     time.Time
}

// fakePruner lists and forgets in-memory rows with the semantics of the real
// store: ordered by key, paged by a key cursor.
type fakePruner struct {
	mu       sync.Mutex
	files    map[string]fakeFile
	listErr  error
	forgot   []string
	listings int
}

func newFakePruner(files ...fakeFile) *fakePruner {
	p := &fakePruner{files: map[string]fakeFile{}}
	for _, f := range files {
		p.files[f.key] = f
	}
	return p
}

func (p *fakePruner) ListIdle(_ context.Context, f catalog.IdleFilter) ([]catalog.IdleEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listings++
	if p.listErr != nil {
		return nil, p.listErr
	}
	var keys []string
	for k, v := range p.files {
		switch {
		case v.ecosystem != f.Ecosystem, !v.accessed.Before(f.IdleBefore), k <= f.AfterKey:
		case f.TenantID != "" && v.tenant != f.TenantID:
		case f.PathContains != "" && !strings.Contains(v.path, f.PathContains):
		case f.PathExcludes != "" && strings.Contains(v.path, f.PathExcludes):
		default:
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if f.Limit > 0 && len(keys) > f.Limit {
		keys = keys[:f.Limit]
	}
	out := make([]catalog.IdleEntry, len(keys))
	for i, k := range keys {
		out[i] = catalog.IdleEntry{TenantID: p.files[k].tenant, StorageKey: k}
	}
	return out, nil
}

func (p *fakePruner) ForgetIdle(_ context.Context, key string, idleBefore time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f, ok := p.files[key]; ok && f.accessed.Before(idleBefore) {
		delete(p.files, key)
		p.forgot = append(p.forgot, key)
	}
	return nil
}

func (p *fakePruner) remaining() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for k := range p.files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var _ catalog.Pruner = (*fakePruner)(nil)

// failingStore fails to delete the keys in fail.
type failingStore struct {
	*memstore.Store
	fail map[string]bool
}

func (s failingStore) Delete(ctx context.Context, key string) error {
	if s.fail[key] {
		return errors.New("storage unavailable")
	}
	return s.Store.Delete(ctx, key)
}

var now = time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)

func day(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

func put(t *testing.T, store *memstore.Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, err := store.Put(context.Background(), k, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
}

func storeKeys(t *testing.T, store *memstore.Store) []string {
	t.Helper()
	page, err := store.ListPrefix(context.Background(), "r1/", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, o := range page.Objects {
		out = append(out, o.Key)
	}
	sort.Strings(out)
	return out
}

func rules() []Rule {
	return []Rule{
		{Name: "by-hash", Ecosystem: "apt", PathContains: "/by-hash/", IdleAfter: 3 * 24 * time.Hour},
		{Name: "files", Ecosystem: "apt", PathExcludes: "/by-hash/", IdleAfter: 30 * 24 * time.Hour},
	}
}

func TestJob_EvictsIdleFilesPerRule(t *testing.T) {
	store := memstore.New()
	put(t, store, "r1/old-hash", "r1/new-hash", "r1/old-deb", "r1/mid-deb", "r1/other-eco")
	src := newFakePruner(
		fakeFile{"t1", "r1/old-hash", "dists/x/by-hash/SHA256/a", "apt", day(5)},
		fakeFile{"t1", "r1/new-hash", "dists/x/by-hash/SHA256/b", "apt", day(1)},
		fakeFile{"t1", "r1/old-deb", "pool/a/a_1_all.deb", "apt", day(40)},
		fakeFile{"t1", "r1/mid-deb", "pool/a/b_1_all.deb", "apt", day(10)},
		fakeFile{"t1", "r1/other-eco", "x.rpm", "rpm", day(400)},
	)
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return store, nil }, Rules: rules(), Now: func() time.Time { return now }}
	res, err := job.Run(context.Background())
	if err != nil || res.Evicted != 2 || res.Failed != 0 {
		t.Fatalf("result = %+v, err = %v, want 2 evicted", res, err)
	}
	if got := strings.Join(storeKeys(t, store), ","); got != "r1/mid-deb,r1/new-hash,r1/other-eco" {
		t.Fatalf("objects left = %s", got)
	}
	if got := strings.Join(src.remaining(), ","); got != "r1/mid-deb,r1/new-hash,r1/other-eco" {
		t.Fatalf("rows left = %s", got)
	}
}

func TestJob_ARuleWithoutAnIdlePeriodIsOff(t *testing.T) {
	store := memstore.New()
	put(t, store, "r1/a")
	src := newFakePruner(fakeFile{"t1", "r1/a", "pool/a", "apt", day(900)})
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return store, nil },
		Rules: []Rule{{Name: "files", Ecosystem: "apt"}}, Now: func() time.Time { return now }}
	if res, err := job.Run(context.Background()); err != nil || res.Evicted != 0 || src.listings != 0 {
		t.Fatalf("result = %+v, err = %v, listings = %d", res, err, src.listings)
	}
}

func TestJob_OneTenantOnly(t *testing.T) {
	store := memstore.New()
	put(t, store, "r1/a", "r1/b")
	src := newFakePruner(
		fakeFile{"t1", "r1/a", "pool/a", "apt", day(90)},
		fakeFile{"t2", "r1/b", "pool/b", "apt", day(90)},
	)
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return store, nil },
		Rules: rules(), TenantID: "t1", Now: func() time.Time { return now }}
	if _, err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(src.remaining(), ","); got != "r1/b" {
		t.Fatalf("rows left = %s, want only the other tenant's", got)
	}
}

// A file that cannot be deleted is counted and kept for the next run; the rest
// are still evicted, and the next run finishes the job.
func TestJob_FailureDoesNotStopTheRun(t *testing.T) {
	mem := memstore.New()
	put(t, mem, "r1/a", "r1/b", "r1/c")
	store := failingStore{Store: mem, fail: map[string]bool{"r1/b": true}}
	src := newFakePruner(
		fakeFile{"t1", "r1/a", "pool/a", "apt", day(90)},
		fakeFile{"t1", "r1/b", "pool/b", "apt", day(90)},
		fakeFile{"t1", "r1/c", "pool/c", "apt", day(90)},
	)
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return store, nil },
		Rules: rules(), BatchSize: 1, Now: func() time.Time { return now }}
	res, err := job.Run(context.Background())
	if err != nil || res.Evicted != 2 || res.Failed != 1 {
		t.Fatalf("result = %+v, err = %v, want 2 evicted and 1 failed", res, err)
	}
	if got := strings.Join(src.remaining(), ","); got != "r1/b" {
		t.Fatalf("rows left = %s", got)
	}
	store.fail = nil
	if res, err := job.Run(context.Background()); err != nil || res.Evicted != 1 {
		t.Fatalf("second run = %+v, err = %v", res, err)
	}
	if len(src.remaining()) != 0 || len(storeKeys(t, mem)) != 0 {
		t.Fatalf("rows %v, objects %v after the second run", src.remaining(), storeKeys(t, mem))
	}
}

// A page of a size smaller than the backlog is worked through with the key
// cursor, and a run stops at its per-rule bound.
func TestJob_PagesAndBoundsARun(t *testing.T) {
	store := memstore.New()
	var files []fakeFile
	for _, k := range []string{"r1/a", "r1/b", "r1/c", "r1/d", "r1/e"} {
		put(t, store, k)
		files = append(files, fakeFile{"t1", k, "pool/" + k, "apt", day(90)})
	}
	src := newFakePruner(files...)
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return store, nil },
		Rules: rules(), BatchSize: 2, MaxPerRule: 4, Now: func() time.Time { return now }}
	res, err := job.Run(context.Background())
	if err != nil || res.Evicted != 4 {
		t.Fatalf("result = %+v, err = %v, want the per-rule bound of 4", res, err)
	}
	if got := strings.Join(src.remaining(), ","); got != "r1/e" {
		t.Fatalf("rows left = %s", got)
	}
}

func TestJob_ListFailureIsAnError(t *testing.T) {
	src := newFakePruner()
	src.listErr = errors.New("database down")
	job := &Job{Source: src, Content: func(context.Context, string) (storage.Store, error) { return memstore.New(), nil }, Rules: rules(), Now: func() time.Time { return now }}
	if _, err := job.Run(context.Background()); err == nil {
		t.Fatal("want an error")
	}
}

// The job's River payload is stored in the queue; its kind and body must not
// drift.
func TestArgs_WireIsStable(t *testing.T) {
	b, err := json.Marshal(Args{})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "{}" || (Args{}).Kind() != "registries.cacheprune" {
		t.Fatalf("args = %s kind %q", b, (Args{}).Kind())
	}
}

func TestJob_StopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	job := &Job{Source: newFakePruner(), Content: func(context.Context, string) (storage.Store, error) { return memstore.New(), nil }, Rules: rules(), Now: func() time.Time { return now }}
	if _, err := job.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
