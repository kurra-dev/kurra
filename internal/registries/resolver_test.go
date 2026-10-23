package registries

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// memStore is a minimal Store for resolver tests: only the Find methods work,
// and it counts lookups so tests can see cache hits.
type memStore struct {
	Store
	mu    sync.Mutex
	rows  []Registry
	calls int
}

func (m *memStore) set(r Registry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == r.ID {
			m.rows[i] = r
			return
		}
	}
	m.rows = append(m.rows, r)
}

func (m *memStore) FindBySlug(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (Registry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	for _, r := range m.rows {
		if r.TenantID == tenantID && r.Ecosystem == ecosystem && r.Slug == slug {
			return r, nil
		}
	}
	return Registry{}, ErrNotFound
}

func (m *memStore) FindByHostname(_ context.Context, hostname string) (Registry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	for _, r := range m.rows {
		if r.Addressing == AddressingHostname && r.Hostname == hostname {
			return r, nil
		}
	}
	return Registry{}, ErrNotFound
}

func (m *memStore) lookups() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func pathReg(id, tenant string, ecosystem ecosystem.Ecosystem, slug string) Registry {
	return Registry{ID: id, TenantID: tenant, Ecosystem: ecosystem, Slug: slug, Addressing: AddressingPath, State: StateActive}
}

func hostReg(id, tenant, slug string) Registry {
	return Registry{
		ID: id, TenantID: tenant, Ecosystem: ecosystem.Docker, Slug: slug, Addressing: AddressingHostname,
		Hostname: slug + ".registry.example.com", State: StateActive,
	}
}

func TestResolvePath_TenantIsolation(t *testing.T) {
	st := &memStore{}
	st.set(pathReg("a", "t1", ecosystem.NPM, "main"))
	st.set(pathReg("b", "t2", ecosystem.NPM, "main"))
	r := NewResolver(st)

	for tenant, want := range map[string]string{"t1": "a", "t2": "b"} {
		got, err := r.ResolvePath(t.Context(), tenant, ecosystem.NPM, "main")
		if err != nil || got.ID != want {
			t.Errorf("tenant %s: got %q, %v; want %q", tenant, got.ID, err, want)
		}
	}
	if _, err := r.ResolvePath(t.Context(), "t3", ecosystem.NPM, "main"); !errors.Is(err, ErrNotFound) {
		t.Errorf("other tenant: err = %v, want ErrNotFound", err)
	}
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.PyPI, "main"); !errors.Is(err, ErrNotFound) {
		t.Errorf("other ecosystem: err = %v, want ErrNotFound", err)
	}
}

func TestResolveHost_GlobalSlugTenantFromRow(t *testing.T) {
	st := &memStore{}
	st.set(hostReg("h1", "t2", "images"))
	r := NewResolver(st)

	got, err := r.ResolveHost(t.Context(), "Images.Registry.Example.COM")
	if err != nil || got.TenantID != "t2" {
		t.Fatalf("got %+v, %v; want tenant t2", got, err)
	}
	if _, err := r.ResolveHost(t.Context(), "other.registry.example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host: err = %v", err)
	}
}

func TestResolve_AddressingMismatchIsNotFound(t *testing.T) {
	st := &memStore{}
	st.set(hostReg("h1", "t1", "images"))
	st.set(pathReg("p1", "t1", ecosystem.NPM, "main"))
	r := NewResolver(st)

	// A hostname-addressed row found through the path lookup must not resolve.
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.Docker, "images"); !errors.Is(err, ErrNotFound) {
		t.Errorf("path lookup of hostname registry: err = %v", err)
	}
	// And vice versa (a path row cannot be reached by hostname).
	if _, err := r.ResolveHost(t.Context(), "main.registry.example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("host lookup of path registry: err = %v", err)
	}
}

func TestResolve_RemovedAndPurged(t *testing.T) {
	st := &memStore{}
	rm := pathReg("a", "t1", ecosystem.NPM, "gone")
	rm.State = StateRemoved
	pg := hostReg("h", "t1", "purged")
	pg.State = StatePurged
	st.set(rm)
	st.set(pg)
	r := NewResolver(st)

	got, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "gone")
	if !errors.Is(err, ErrRemoved) || errors.Is(err, ErrNotFound) || got.ID != "a" {
		t.Errorf("removed: %+v, %v", got, err)
	}
	if _, err := r.ResolveHost(t.Context(), "purged.registry.example.com"); !errors.Is(err, ErrRemoved) {
		t.Errorf("purged: err = %v", err)
	}
}

func TestResolver_CacheTTLAndStaleness(t *testing.T) {
	now := time.Now()
	st := &memStore{}
	st.set(pathReg("a", "t1", ecosystem.NPM, "main"))
	r := NewResolver(st, WithResolverTTL(time.Minute), withResolverClock(func() time.Time { return now }))

	resolve := func() error { _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "main"); return err }
	if err := resolve(); err != nil {
		t.Fatal(err)
	}
	if err := resolve(); err != nil || st.lookups() != 1 {
		t.Fatalf("second resolve: err %v, lookups %d, want a cache hit", err, st.lookups())
	}

	// The row is removed behind the resolver's back: still served from cache
	// until the TTL ends, then seen as removed.
	gone := pathReg("a", "t1", ecosystem.NPM, "main")
	gone.State = StateRemoved
	st.set(gone)
	if err := resolve(); err != nil {
		t.Fatalf("within TTL: err = %v, want stale success", err)
	}
	now = now.Add(time.Minute)
	if err := resolve(); !errors.Is(err, ErrRemoved) {
		t.Fatalf("after TTL: err = %v, want ErrRemoved", err)
	}
}

func TestResolver_InvalidateDropsPathAndHost(t *testing.T) {
	st := &memStore{}
	p := pathReg("a", "t1", ecosystem.NPM, "main")
	h := hostReg("h", "t1", "images")
	st.set(p)
	st.set(h)
	r := NewResolver(st)
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveHost(t.Context(), h.Hostname); err != nil {
		t.Fatal(err)
	}

	p.State, h.State = StateRemoved, StateRemoved
	st.set(p)
	st.set(h)
	r.Invalidate(p)
	r.Invalidate(h)
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "main"); !errors.Is(err, ErrRemoved) {
		t.Errorf("path after invalidate: %v", err)
	}
	if _, err := r.ResolveHost(t.Context(), h.Hostname); !errors.Is(err, ErrRemoved) {
		t.Errorf("host after invalidate: %v", err)
	}

	// Invalidating one tenant's registry leaves another tenant's same slug cached.
	q := pathReg("b", "t2", ecosystem.NPM, "main")
	st.set(q)
	if _, err := r.ResolvePath(t.Context(), "t2", ecosystem.NPM, "main"); err != nil {
		t.Fatal(err)
	}
	before := st.lookups()
	r.Invalidate(p)
	if _, err := r.ResolvePath(t.Context(), "t2", ecosystem.NPM, "main"); err != nil || st.lookups() != before {
		t.Errorf("other tenant's entry was dropped (lookups %d -> %d, err %v)", before, st.lookups(), err)
	}
}

func TestResolver_NotFoundIsNotCached(t *testing.T) {
	st := &memStore{}
	r := NewResolver(st)
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "new"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	st.set(pathReg("a", "t1", ecosystem.NPM, "new"))
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "new"); err != nil {
		t.Errorf("a registry created after a miss must resolve at once: %v", err)
	}
}

func TestResolver_CacheIsBounded(t *testing.T) {
	st := &memStore{}
	for i := 0; i < 20; i++ {
		st.set(pathReg(string(rune('a'+i)), "t1", ecosystem.NPM, "s"+string(rune('a'+i))))
	}
	r := NewResolver(st, WithResolverMaxEntries(5))
	for i := 0; i < 20; i++ {
		if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "s"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
		if r.Len() > 5 {
			t.Fatalf("cache grew to %d entries, max 5", r.Len())
		}
	}
}

func TestResolver_TTLZeroDisablesCache(t *testing.T) {
	st := &memStore{}
	st.set(pathReg("a", "t1", ecosystem.NPM, "main"))
	r := NewResolver(st, WithResolverTTL(0))
	for i := 0; i < 3; i++ {
		if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.NPM, "main"); err != nil {
			t.Fatal(err)
		}
	}
	if st.lookups() != 3 {
		t.Errorf("lookups = %d, want 3", st.lookups())
	}
}

func TestResolver_InvalidateNilSafe(t *testing.T) {
	var r *Resolver
	r.Invalidate(Registry{})
}

func TestFromContext(t *testing.T) {
	if _, ok := FromContext(t.Context()); ok {
		t.Fatal("empty context has a registry")
	}
	reg := pathReg("a", "t1", ecosystem.NPM, "main")
	got, ok := FromContext(NewContext(t.Context(), reg))
	if !ok || got.ID != "a" {
		t.Errorf("FromContext = %+v, %v", got, ok)
	}
}
