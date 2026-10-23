package reservations

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// DenyReason says why a mirror must not serve a name.
type DenyReason string

const (
	// DenyEverHosted: the tenant has published the name to a hosted
	// registry.
	DenyEverHosted DenyReason = "ever_hosted"
	// DenyReserved: a reservation in the tenant's organisation covers the
	// name.
	DenyReserved DenyReason = "reserved"
)

// Denial is the outcome of MirrorDenied.
type Denial struct {
	Denied bool
	Reason DenyReason
	// Status is the HTTP status to answer with when Denied.
	Status int
}

// DeniedStatus is the status a mirror answers with for a denied name: 403,
// except for NuGet, whose clients treat a 404 as "not in this source" and
// move on to the next one.
func DeniedStatus(ecosystem ecosystem.Ecosystem) int {
	if ecosystem == registries.NuGet {
		return http.StatusNotFound
	}
	return http.StatusForbidden
}

// IsGoToolchain reports whether module is golang.org/toolchain or a path
// below it, the module the go command fetches its toolchains from. The match
// is exact: module paths are case-sensitive.
func IsGoToolchain(module string) bool {
	return module == "golang.org/toolchain" || strings.HasPrefix(module, "golang.org/toolchain/")
}

// ignoresEverHosted is true where the ever-hosted record must not feed the
// deny list: hostname-addressed registries (a registry's own host is its
// namespace, so a name hosted in one cannot shadow the same name on a
// mirror's host) and classic Helm repositories. Explicit reservations still
// deny there.
func ignoresEverHosted(ecosystem ecosystem.Ecosystem, addressing registries.Addressing) bool {
	return addressing == registries.AddressingHostname || ecosystem == registries.Helm
}

// Deny cache defaults. Staleness across kurra instances is bounded by the
// TTL; this instance's own changes invalidate at once.
const (
	DefaultDenyTTL     = 10 * time.Second
	DefaultDenyEntries = 8192
)

// Invalidator drops cached deny decisions after a change. An empty tenantID
// drops the ecosystem's decisions for every tenant, which is what an
// organisation-wide reservation change needs.
type Invalidator interface {
	Invalidate(tenantID string, ecosystem ecosystem.Ecosystem)
}

// DenierOption tunes NewDenier.
type DenierOption func(*Denier)

// WithDenyTTL sets how long a decision is cached. Zero or negative disables
// caching.
func WithDenyTTL(d time.Duration) DenierOption { return func(x *Denier) { x.ttl = d } }

// WithDenyMaxEntries bounds the cache size.
func WithDenyMaxEntries(n int) DenierOption { return func(x *Denier) { x.max = n } }

func withDenyClock(now func() time.Time) DenierOption { return func(x *Denier) { x.now = now } }

// Denier decides whether a tenant's mirror may serve a package name, from
// the organisation's reservations and the tenant's ever-hosted record, with
// a small bounded cache. Safe for concurrent use.
type Denier struct {
	reservations Store
	everHosted   EverHostedStore
	ttl          time.Duration
	max          int
	now          func() time.Time

	mu      sync.Mutex
	entries map[denyKey]denyEntry
}

type denyKey struct {
	tenantID  string
	ecosystem ecosystem.Ecosystem
	name      string
	// reservationsOnly: the decision ignored the ever-hosted record.
	reservationsOnly bool
}

type denyEntry struct {
	denial  Denial
	expires time.Time
}

// NewDenier returns a Denier reading from the two stores.
func NewDenier(rs Store, eh EverHostedStore, opts ...DenierOption) *Denier {
	d := &Denier{
		reservations: rs, everHosted: eh, ttl: DefaultDenyTTL, max: DefaultDenyEntries,
		now: time.Now, entries: map[denyKey]denyEntry{},
	}
	for _, o := range opts {
		o(d)
	}
	return d
}

// MirrorDenied reports whether a mirror registry of the tenant, addressed as
// addressing, must refuse name. Names are denied when the tenant ever hosted
// them or a reservation anywhere in the tenant's organisation covers them,
// except that hostname-addressed ecosystems and classic Helm look at
// reservations only. A denial applies to cached copies as well, so callers
// check before serving from cache. On error the caller should fail closed
// (refuse) rather than serve a name that might be hosted here.
//
// The npm, PyPI, Cargo, RubyGems, Go, Composer, NuGet, Maven, Terraform,
// Docker and Helm mirrors call it; the other ecosystems' mirror handlers do
// not yet. A Terraform name is "namespace/type" or "namespace/name/system",
// and only the namespace is matched. A Docker name is the repository name
// (library/<name> for a single segment on Docker Hub). A Helm name is the
// chart name: the index entry's name in a classic repository, the last
// segment of the repository path in an OCI one. golang.org/toolchain and the paths below it are never
// denied: the go command downloads its own toolchains through the proxy.
func (d *Denier) MirrorDenied(ctx context.Context, tenantID string, eco ecosystem.Ecosystem, name string, addressing registries.Addressing) (Denial, error) {
	if eco == registries.Go && IsGoToolchain(name) {
		return Denial{}, nil
	}
	norm := NormalizeName(eco, name)
	ignore := ignoresEverHosted(eco, addressing)
	key := denyKey{tenantID, eco, norm, ignore}
	if den, ok := d.cached(key); ok {
		return den, nil
	}

	den := Denial{}
	rs, err := d.reservations.ListForOrgOf(ctx, tenantID, eco)
	if err != nil {
		return Denial{}, err
	}
	for _, r := range rs {
		if Covers(eco, r.NormalizedPattern, name) {
			den = Denial{Denied: true, Reason: DenyReserved}
			break
		}
	}
	if !den.Denied && !ignore {
		hosted, err := d.hosted(ctx, tenantID, eco, name)
		if err != nil {
			return Denial{}, err
		}
		if hosted {
			den = Denial{Denied: true, Reason: DenyEverHosted}
		}
	}
	if den.Denied {
		den.Status = DeniedStatus(eco)
	}
	d.put(key, den)
	return den, nil
}

// MirrorDenyFilter returns a predicate that reports whether a mirror of the
// tenant must refuse a name, for filtering a whole index of names (RubyGems'
// versions and names documents) with one read of the reservations and the
// ever-hosted record instead of one lookup per name. A nil predicate means
// nothing is denied. It is not cached: the sets are read on every call, and an
// error means the caller must refuse the index.
func (d *Denier) MirrorDenyFilter(ctx context.Context, tenantID string, eco ecosystem.Ecosystem, addressing registries.Addressing) (func(name string) bool, error) {
	rs, err := d.reservations.ListForOrgOf(ctx, tenantID, eco)
	if err != nil {
		return nil, err
	}
	var globs [][]string
	for _, r := range rs {
		if _, g, err := compile(eco, r.NormalizedPattern); err == nil {
			globs = append(globs, g)
		}
	}
	hosted := map[string]struct{}{}
	if !ignoresEverHosted(eco, addressing) {
		filter := EverHostedFilter{Ecosystem: eco, Limit: 1000}
		for {
			page, err := d.everHosted.List(ctx, tenantID, filter)
			if err != nil {
				return nil, err
			}
			for _, rec := range page.Records {
				hosted[rec.Name] = struct{}{}
			}
			if !page.HasMore || page.NextCursor == "" {
				break
			}
			filter.Cursor = page.NextCursor
		}
	}
	if len(globs) == 0 && len(hosted) == 0 {
		return nil, nil
	}
	rule := rules[string(eco)]
	return func(name string) bool {
		if _, ok := hosted[NormalizeName(eco, name)]; ok {
			return true
		}
		for _, g := range globs {
			if coversGlobs(rule, g, name) {
				return true
			}
		}
		return false
	}, nil
}

// hosted looks the name up in the ever-hosted record. A name the record
// cannot hold (a bare Maven groupId, which a directory listing asks about)
// is not in it.
func (d *Denier) hosted(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if _, err := NameKey(ecosystem, name); err != nil {
		return false, nil
	}
	return d.everHosted.Has(ctx, tenantID, ecosystem, name)
}

// RecordPublish records name in the ever-hosted record and drops this
// instance's cached decisions for it. The hosted publish path calls it for
// every accepted publish; it is idempotent.
//
// Not yet called by the hosted publish handlers.
func (d *Denier) RecordPublish(ctx context.Context, tenantID string, eco ecosystem.Ecosystem, name, registryID string) (EverHosted, error) {
	rec, created, err := d.everHosted.RecordPublish(ctx, tenantID, eco, name, registryID)
	if err != nil {
		return EverHosted{}, err
	}
	if created {
		d.Invalidate(tenantID, eco)
	}
	return rec, nil
}

func (d *Denier) cached(key denyKey) (Denial, bool) {
	if d.ttl <= 0 {
		return Denial{}, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.entries[key]
	if !ok {
		return Denial{}, false
	}
	if !d.now().Before(e.expires) {
		delete(d.entries, key)
		return Denial{}, false
	}
	return e.denial, true
}

func (d *Denier) put(key denyKey, den Denial) {
	if d.ttl <= 0 || d.max <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.entries[key]; !exists && len(d.entries) >= d.max {
		now := d.now()
		for k, e := range d.entries {
			if !now.Before(e.expires) {
				delete(d.entries, k)
			}
		}
		for k := range d.entries {
			if len(d.entries) < d.max {
				break
			}
			delete(d.entries, k)
		}
	}
	d.entries[key] = denyEntry{denial: den, expires: d.now().Add(d.ttl)}
}

// Invalidate drops cached decisions for the ecosystem: the tenant's, or
// every tenant's when tenantID is empty. Safe on a nil Denier.
func (d *Denier) Invalidate(tenantID string, ecosystem ecosystem.Ecosystem) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for k := range d.entries {
		if k.ecosystem == ecosystem && (tenantID == "" || k.tenantID == tenantID) {
			delete(d.entries, k)
		}
	}
}

// Len is the number of cached decisions, for tests and metrics.
func (d *Denier) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.entries)
}

var _ Invalidator = (*Denier)(nil)
