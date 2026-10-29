package registries

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// ErrRemoved is returned by the Resolver for a registry that exists but is
// removed or purged. Callers answer 404 like an unknown slug, but can tell
// the two apart (for logging, or to say a restore is possible).
var ErrRemoved = errors.New("registries: registry is removed")

// Resolver defaults. Staleness across kurra instances is bounded by the TTL;
// within one instance the admin API invalidates explicitly.
const (
	DefaultResolverTTL     = 10 * time.Second
	DefaultResolverEntries = 4096

	// A hostname that resolves to no registry is remembered briefly, in a
	// cache of its own: the registry listener answers any Host header, so
	// without it every junk host would be a database query, and a flood of
	// them could not push real registries out of the main cache.
	DefaultResolverMissTTL     = 5 * time.Second
	DefaultResolverMissEntries = 1024
)

// Invalidator is told when a registry changes state so cached resolutions
// of it are dropped at once.
type Invalidator interface {
	Invalidate(r Registry)
}

// ResolverOption tunes NewResolver.
type ResolverOption func(*Resolver)

// WithResolverTTL sets how long a resolution is cached. Zero or negative
// disables caching.
func WithResolverTTL(d time.Duration) ResolverOption { return func(r *Resolver) { r.ttl = d } }

// WithResolverMaxEntries bounds the cache size.
func WithResolverMaxEntries(n int) ResolverOption { return func(r *Resolver) { r.max = n } }

// WithResolverMissTTL sets how long an unknown hostname is remembered. Zero
// or negative disables it.
func WithResolverMissTTL(d time.Duration) ResolverOption { return func(r *Resolver) { r.missTTL = d } }

func withResolverClock(now func() time.Time) ResolverOption { return func(r *Resolver) { r.now = now } }

// Resolver maps a request's address to a registry row: (tenant, ecosystem,
// path slug) for path-addressed registries, or the Host's full hostname for
// hostname-addressed ones. Removed and purged registries resolve to
// ErrRemoved. Safe for concurrent use.
type Resolver struct {
	store Store
	ttl   time.Duration
	max   int
	now   func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
	// epoch counts invalidations. A resolution loaded while one happened is
	// not cached, and a request resolved before one can be told apart from a
	// request resolved after it (see Epoch). Written under mu.
	epoch atomic.Uint64

	missTTL time.Duration
	misses  map[string]time.Time
}

type cacheEntry struct {
	reg     Registry
	expires time.Time
}

// NewResolver returns a Resolver reading from store.
func NewResolver(store Store, opts ...ResolverOption) *Resolver {
	r := &Resolver{
		store: store, ttl: DefaultResolverTTL, max: DefaultResolverEntries,
		now: time.Now, entries: map[string]cacheEntry{},
		missTTL: DefaultResolverMissTTL, misses: map[string]time.Time{},
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

func pathKey(tenantID string, ecosystem ecosystem.Ecosystem, slug string) string {
	return "p\x00" + tenantID + "\x00" + string(ecosystem) + "\x00" + slug
}

func hostKey(hostname string) string { return "h\x00" + hostname }

// ResolvePath finds a path-addressed registry of the tenant. ErrNotFound
// for an unknown slug (or one that is not path-addressed), ErrRemoved for a
// removed or purged registry.
func (r *Resolver) ResolvePath(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (Registry, error) {
	return r.resolve(pathKey(tenantID, ecosystem, slug), AddressingPath, func() (Registry, error) {
		return r.store.FindBySlug(ctx, tenantID, ecosystem, slug)
	})
}

// ResolveHost finds a hostname-addressed registry by any of its hostnames
// (lowercase, no port). Hostnames are global, so no tenant is given; the
// tenant comes from the row.
func (r *Resolver) ResolveHost(ctx context.Context, hostname string) (Registry, error) {
	hostname = strings.ToLower(hostname)
	key := hostKey(hostname)
	if r.knownMissing(key) {
		return Registry{}, ErrNotFound
	}
	reg, err := r.resolve(key, AddressingHostname, func() (Registry, error) {
		return r.store.FindByHostname(ctx, hostname)
	})
	if errors.Is(err, ErrNotFound) {
		r.putMissing(key)
	}
	return reg, err
}

func (r *Resolver) knownMissing(key string) bool {
	if r.missTTL <= 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	until, ok := r.misses[key]
	if !ok {
		return false
	}
	if !r.now().Before(until) {
		delete(r.misses, key)
		return false
	}
	return true
}

func (r *Resolver) putMissing(key string) {
	if r.missTTL <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if _, exists := r.misses[key]; !exists && len(r.misses) >= DefaultResolverMissEntries {
		for k, until := range r.misses {
			if !now.Before(until) {
				delete(r.misses, k)
			}
		}
		for k := range r.misses {
			if len(r.misses) < DefaultResolverMissEntries {
				break
			}
			delete(r.misses, k)
		}
	}
	r.misses[key] = now.Add(r.missTTL)
}

// Epoch is the count of invalidations so far. A request that reads it before
// resolving its registry holds a resolution at least that recent: one read
// before an invalidation is lower than Epoch read after it.
func (r *Resolver) Epoch() uint64 {
	if r == nil {
		return 0
	}
	return r.epoch.Load()
}

func (r *Resolver) resolve(key string, want Addressing, load func() (Registry, error)) (Registry, error) {
	epoch := r.epoch.Load()
	reg, ok := r.cached(key)
	if !ok {
		var err error
		if reg, err = load(); err != nil {
			return Registry{}, err
		}
		r.put(key, reg, epoch)
	}
	// A Helm registry is found by its slug whichever way it is addressed:
	// an OCI registry on its hostname also has the classic chart repository
	// at /helm/<slug>/.
	if reg.Addressing != want && (want != AddressingPath || reg.Ecosystem != ecosystem.Helm) {
		return Registry{}, ErrNotFound
	}
	if reg.State != StateActive || reg.TenantRemoved {
		return reg, ErrRemoved
	}
	return reg, nil
}

// InvalidateTenant drops every cached resolution of the tenant's registries,
// so the removal, restore or purge of the tenant applies at once on this
// instance.
func (r *Resolver) InvalidateTenant(tenantID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch.Add(1)
	for key, e := range r.entries {
		if e.reg.TenantID == tenantID {
			delete(r.entries, key)
		}
	}
}

// InvalidateAll drops every cached resolution.
func (r *Resolver) InvalidateAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch.Add(1)
	clear(r.entries)
	clear(r.misses)
}

func (r *Resolver) cached(key string) (Registry, bool) {
	if r.ttl <= 0 {
		return Registry{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[key]
	if !ok {
		return Registry{}, false
	}
	if !r.now().Before(e.expires) {
		delete(r.entries, key)
		return Registry{}, false
	}
	return e.reg, true
}

// put caches reg under key, unless an invalidation happened since epoch was
// read before it was loaded: the row may be from before the change.
func (r *Resolver) put(key string, reg Registry, epoch uint64) {
	if r.ttl <= 0 || r.max <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epoch.Load() != epoch {
		return
	}
	if _, exists := r.entries[key]; !exists && len(r.entries) >= r.max {
		now := r.now()
		for k, e := range r.entries {
			if !now.Before(e.expires) {
				delete(r.entries, k)
			}
		}
		// Still full of live entries: drop an arbitrary one.
		for k := range r.entries {
			if len(r.entries) < r.max {
				break
			}
			delete(r.entries, k)
		}
	}
	r.entries[key] = cacheEntry{reg: reg, expires: r.now().Add(r.ttl)}
}

// Invalidate drops cached resolutions of reg, under every hostname it has
// been reached by, and remembered misses of its primary hostname (a name that
// was unknown a moment ago may have just been claimed). Safe on a nil
// Resolver.
func (r *Resolver) Invalidate(reg Registry) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch.Add(1)
	delete(r.entries, pathKey(reg.TenantID, reg.Ecosystem, reg.Slug))
	if reg.Hostname != "" {
		key := hostKey(strings.ToLower(reg.Hostname))
		delete(r.entries, key)
		delete(r.misses, key)
	}
	if reg.ID == "" {
		return
	}
	for key, e := range r.entries {
		if e.reg.ID == reg.ID {
			delete(r.entries, key)
		}
	}
}

// Len is the number of cached resolutions, for tests and metrics.
func (r *Resolver) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}
