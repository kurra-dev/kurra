package tenancy

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/org"
)

// liveStores holds settings that can change under the cache.
type liveStores struct {
	mu     sync.Mutex
	tenant map[string]any
	orgSet map[string]any
	// onRead, if set, runs once inside a lookup, before it returns.
	onRead func()
}

func (l *liveStores) set(tenant, organization map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tenant, l.orgSet = tenant, organization
}

type liveTenants struct {
	Store
	s *liveStores
}

func (l liveTenants) GetTenant(context.Context, string) (Tenant, error) {
	l.s.mu.Lock()
	settings, onRead := l.s.tenant, l.s.onRead
	l.s.onRead = nil
	l.s.mu.Unlock()
	if onRead != nil {
		onRead()
	}
	return Tenant{ID: "t1", OrganizationID: "o1", Settings: settings}, nil
}

type liveOrgs struct {
	org.Store
	s *liveStores
}

func (l liveOrgs) GetOrganization(context.Context, string) (org.Organization, error) {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	return org.Organization{ID: "o1", Settings: l.s.orgSet}, nil
}

func newLiveCache(s *liveStores) *CachedEffectiveSettings {
	return NewCachedEffectiveSettings(liveTenants{s: s}, liveOrgs{s: s})
}

func TestCachedEffectiveSettings_InvalidateShowsTheNextWrite(t *testing.T) {
	stores := &liveStores{tenant: map[string]any{"advisory_block_enabled": false}}
	cache := newLiveCache(stores)
	ctx := context.Background()

	got, _ := cache.EffectiveSettings(ctx, "t1")
	if got["advisory_block_enabled"] != false {
		t.Fatalf("settings = %v", got)
	}
	stores.set(map[string]any{"advisory_block_enabled": true}, nil)
	if got, _ = cache.EffectiveSettings(ctx, "t1"); got["advisory_block_enabled"] != false {
		t.Fatalf("a cached lookup saw the write before it was invalidated: %v", got)
	}

	cache.Invalidate("t1")
	if got, _ = cache.EffectiveSettings(ctx, "t1"); got["advisory_block_enabled"] != true {
		t.Fatalf("after Invalidate: %v, want the new value", got)
	}

	// An organization's change reaches every tenant that inherits it.
	stores.set(map[string]any{"advisory_block_enabled": true}, map[string]any{"advisory_block_enabled": false})
	cache.InvalidateAll()
	if got, _ = cache.EffectiveSettings(ctx, "t1"); got["advisory_block_enabled"] != false {
		t.Fatalf("after InvalidateAll: %v, want the organization's override", got)
	}
}

// A lookup that began before an invalidation may have read the old value, so it
// must not be cached over it.
func TestCachedEffectiveSettings_AnInvalidationDuringALookupIsNotUndone(t *testing.T) {
	stores := &liveStores{tenant: map[string]any{"k": "old"}}
	cache := newLiveCache(stores)
	ctx := context.Background()

	stores.onRead = func() {
		cache.Invalidate("t1") // lands while this lookup is reading "old"
		stores.set(map[string]any{"k": "new"}, nil)
	}
	if got, _ := cache.EffectiveSettings(ctx, "t1"); got["k"] != "old" {
		t.Fatalf("first lookup = %v, want the value it read", got)
	}
	if got, _ := cache.EffectiveSettings(ctx, "t1"); got["k"] != "new" {
		t.Fatalf("second lookup = %v: the stale read was cached over the invalidation", got)
	}
}

func TestSetSettingsCacheTTL(t *testing.T) {
	t.Cleanup(func() { SetSettingsCacheTTL(0) })

	if got := currentSettingsCacheTTL(); got != DefaultSettingsCacheTTL {
		t.Fatalf("default TTL = %s, want %s", got, DefaultSettingsCacheTTL)
	}
	SetSettingsCacheTTL(2 * time.Second)
	if got := currentSettingsCacheTTL(); got != 2*time.Second {
		t.Fatalf("TTL = %s, want 2s", got)
	}
	SetSettingsCacheTTL(-time.Second)
	if got := currentSettingsCacheTTL(); got != DefaultSettingsCacheTTL {
		t.Fatalf("non-positive TTL = %s, want the default", got)
	}
}
