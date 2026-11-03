package tenancy

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/org"
)

// DefaultSettingsCacheTTL bounds how stale a tenant's effective-settings
// lookup can be — the same tradeoff internal/api/oci.go's upstreamCacheTTL
// makes for upstream lookups: short enough that a settings change (e.g.
// flipping disabled_ecosystems) takes effect quickly, long enough to spare a DB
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
	// flights are the reads in progress, one per tenant, which every lookup
	// that misses while it runs waits on instead of reading again.
	flights map[string]*settingsFlight
}

// settingsFlight is one read of a tenant's settings. Its result fields are set
// before done is closed.
type settingsFlight struct {
	done chan struct{}
	// stale is set, under the cache's lock, by an invalidation that lands
	// while the read runs: it may have read what changed, so its result is
	// handed to the lookups already waiting but not cached, and later lookups
	// read again.
	stale bool
	entry cachedSettings
	err   error
}

// settingsLookupTimeout bounds one read, which outlives the request that began
// it when other lookups are waiting on it too.
const settingsLookupTimeout = 10 * time.Second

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
	return &CachedEffectiveSettings{
		tenants: tenants,
		orgs:    orgs,
		entries: make(map[string]cachedSettings),
		flights: make(map[string]*settingsFlight),
	}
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

// lookup is the one read-through path: the TTL check, then a DB read shared
// by every lookup of the tenant that misses while it runs. Every accessor goes
// through it.
func (c *CachedEffectiveSettings) lookup(ctx context.Context, tenantID string) (cachedSettings, error) {
	// The clock is read before the lock so that a hit holds it only for the
	// map read.
	now := time.Now()
	c.mu.Lock()
	if entry, ok := c.entries[tenantID]; ok && now.Before(entry.expiresAt) {
		c.mu.Unlock()
		return entry, nil
	}
	f, ok := c.flights[tenantID]
	if !ok {
		f = &settingsFlight{done: make(chan struct{})}
		c.flights[tenantID] = f
		go c.read(context.WithoutCancel(ctx), tenantID, f)
	}
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.entry, f.err
	case <-ctx.Done():
		return cachedSettings{}, ctx.Err()
	}
}

func (c *CachedEffectiveSettings) read(ctx context.Context, tenantID string, f *settingsFlight) {
	ctx, cancel := context.WithTimeout(ctx, settingsLookupTimeout)
	defer cancel()
	effective, orgSettings, err := c.resolve(ctx, tenantID)
	if err != nil {
		slog.ErrorContext(ctx, "effective settings lookup failed", "tenant_id", tenantID, "err", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(f.done)
	f.err = err
	if err == nil {
		f.entry = cachedSettings{settings: effective, org: orgSettings, floors: FloorsOf(orgSettings), expiresAt: time.Now().Add(currentSettingsCacheTTL())}
	}
	if f.stale {
		return
	}
	delete(c.flights, tenantID)
	if err == nil {
		c.entries[tenantID] = f.entry
	}
}

// resolve reads the settings, turning a panic into an error: the read runs on
// its own goroutine, outside any request's recovery.
func (c *CachedEffectiveSettings) resolve(ctx context.Context, tenantID string) (effective, orgSettings map[string]any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("tenancy: settings lookup panicked: %v", p)
		}
	}()
	return resolveSettings(ctx, c.tenants, c.orgs, tenantID)
}

// staleFlight marks tenantID's read in progress, if any, as begun before an
// invalidation. Call it with c.mu held.
func (c *CachedEffectiveSettings) staleFlight(tenantID string) {
	if f, ok := c.flights[tenantID]; ok {
		f.stale = true
		delete(c.flights, tenantID)
	}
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
	c.staleFlight(tenantID)
	delete(c.entries, tenantID)
}

// InvalidateAll drops every tenant's cached settings: an organization's
// settings changed, which each of its tenants inherits.
func (c *CachedEffectiveSettings) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.flights {
		c.staleFlight(id)
	}
	clear(c.entries)
}
