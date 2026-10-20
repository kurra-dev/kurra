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

// cachedSettings is one tenant's cached lookup. Every accessor is served from
// the same entry, so they agree with each other and share one DB read.
type cachedSettings struct {
	settings  map[string]any // effective
	org       map[string]any // the organization's own keys
	floors    Floors
	expiresAt time.Time
}

// NewCachedEffectiveSettings wraps tenants/orgs with a settingsCacheTTL
// cache over EffectiveSettings.
func NewCachedEffectiveSettings(tenants Store, orgs org.Store) *CachedEffectiveSettings {
	return &CachedEffectiveSettings{tenants: tenants, orgs: orgs, entries: make(map[string]cachedSettings)}
}

// EffectiveSettings returns tenantID's effective settings (see
// EffectiveSettings, the uncached function this wraps), serving a cached
// value when one hasn't expired yet. Callers must not mutate the result.
func (c *CachedEffectiveSettings) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	e, err := c.lookup(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return e.settings, nil
}

// OrgSettings returns what tenantID's organization itself sets, before any
// tenant value is merged in. It reads through the same cache entry as
// EffectiveSettings. Callers must not mutate the result.
func (c *CachedEffectiveSettings) OrgSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	e, err := c.lookup(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return e.org, nil
}

// Floors returns what tenantID's organization requires of it. It is read
// through the same cache entry as EffectiveSettings and never served stale: a
// failed lookup is an error, not the last value read.
func (c *CachedEffectiveSettings) Floors(ctx context.Context, tenantID string) (Floors, error) {
	e, err := c.lookup(ctx, tenantID)
	if err != nil {
		return Floors{}, err
	}
	return e.floors, nil
}

// lookup is the one read-through path: the TTL check, the DB read and the
// generation guard. Every accessor goes through it.
func (c *CachedEffectiveSettings) lookup(ctx context.Context, tenantID string) (cachedSettings, error) {
	c.mu.Lock()
	entry, ok := c.entries[tenantID]
	gen := c.gen
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry, nil
	}

	effective, orgSettings, err := resolveSettings(ctx, c.tenants, c.orgs, tenantID)
	if err != nil {
		slog.ErrorContext(ctx, "effective settings lookup failed", "tenant_id", tenantID, "err", err)
		return cachedSettings{}, err
	}

	fresh := cachedSettings{settings: effective, org: orgSettings, floors: FloorsOf(orgSettings), expiresAt: time.Now().Add(currentSettingsCacheTTL())}
	c.mu.Lock()
	if c.gen == gen {
		c.entries[tenantID] = fresh
	}
	c.mu.Unlock()

	return fresh, nil
}

// LastKnown returns the effective settings last read for tenantID, however old,
// unless an invalidation has removed them since. It is for a decision that must
// keep holding while the settings store is unreachable. Callers must not mutate
// the result.
func (c *CachedEffectiveSettings) LastKnown(tenantID string) (map[string]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[tenantID]
	if !ok {
		return nil, false
	}
	return entry.settings, true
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
