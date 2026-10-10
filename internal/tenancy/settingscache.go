package tenancy

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/org"
)

// DefaultSettingsCacheTTL bounds how stale a tenant's effective-settings
// lookup can be — the same tradeoff internal/api/oci.go's upstreamCacheTTL
// makes for upstream lookups: short enough that a settings change (e.g.
// flipping fetch_mode) takes effect quickly, long enough to spare a DB
// round trip on every cache miss. Not a full invalidation design; that
// isn't needed yet. KURRA_SETTINGS_CACHE_TTL overrides it.
const DefaultSettingsCacheTTL = 30 * time.Second

var settingsCacheTTL atomic.Int64

// SetSettingsCacheTTL changes how long every CachedEffectiveSettings keeps a
// tenant's settings; a non-positive d restores DefaultSettingsCacheTTL. Call
// it once at startup.
func SetSettingsCacheTTL(d time.Duration) {
	if d <= 0 {
		d = DefaultSettingsCacheTTL
	}
	settingsCacheTTL.Store(int64(d))
}

func currentSettingsCacheTTL() time.Duration {
	if d := settingsCacheTTL.Load(); d > 0 {
		return time.Duration(d)
	}
	return DefaultSettingsCacheTTL
}

// CachedEffectiveSettings is a short-TTL read-through cache over
// EffectiveSettings, for callers (cache.Gateway, on every miss) that can't
// afford a DB round trip per lookup. Implements cache.SettingsResolver.
type CachedEffectiveSettings struct {
	tenants Store
	orgs    org.Store

	mu      sync.Mutex
	entries map[string]cachedSettings
	// gen counts invalidations. A lookup that started before one may have read
	// what changed, so its result is returned but not cached.
	gen uint64
}

type cachedSettings struct {
	settings  map[string]any
	expiresAt time.Time
}

// NewCachedEffectiveSettings wraps tenants/orgs with a settingsCacheTTL
// cache over EffectiveSettings.
func NewCachedEffectiveSettings(tenants Store, orgs org.Store) *CachedEffectiveSettings {
	return &CachedEffectiveSettings{tenants: tenants, orgs: orgs, entries: make(map[string]cachedSettings)}
}

// EffectiveSettings returns tenantID's effective settings (see
// EffectiveSettings, the uncached function this wraps), serving a cached
// value when one hasn't expired yet.
func (c *CachedEffectiveSettings) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	c.mu.Lock()
	entry, ok := c.entries[tenantID]
	gen := c.gen
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.settings, nil
	}

	settings, err := EffectiveSettings(ctx, c.tenants, c.orgs, tenantID)
	if err != nil {
		slog.ErrorContext(ctx, "effective settings lookup failed", "tenant_id", tenantID, "err", err)
		return nil, err
	}

	c.mu.Lock()
	if c.gen == gen {
		c.entries[tenantID] = cachedSettings{settings: settings, expiresAt: time.Now().Add(currentSettingsCacheTTL())}
	}
	c.mu.Unlock()

	return settings, nil
}

// Invalidate drops tenantID's cached settings, so the next lookup reads what
// was just written. Call it after the write commits.
func (c *CachedEffectiveSettings) Invalidate(tenantID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	delete(c.entries, tenantID)
}

// InvalidateAll drops every tenant's cached settings: an organization's
// settings changed, which each of its tenants inherits.
func (c *CachedEffectiveSettings) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
}
