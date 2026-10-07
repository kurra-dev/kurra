// Package blockindex records artifacts a gate refused for a tenant. A refused
// pull is stopped before anything is fetched, so it never reaches the
// catalog; this index is what lets the UI list blocked and quarantined
// packages and lets later checks act on them.
package blockindex

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/policy"
)

// Statuses of an indexed refusal.
const (
	StatusActive   = "active"
	StatusResolved = "resolved"
	StatusExcepted = "excepted"
)

// ErrNotFound is returned for an entry outside the tenant or absent.
var ErrNotFound = errors.New("blockindex: not found")

// Event is one refusal to record.
type Event struct {
	TenantID   string
	Ecosystem  string
	Name       string
	Version    string
	Path       string
	Gate       string
	Decision   policy.Decision
	Reasons    []string
	References []string
	// AvailableAt is when a version refused for its release age clears the
	// policy; nil when unknown or not age-related.
	AvailableAt *time.Time
}

// ListedGates are the gates whose refusals hide a version from package
// listings. Release age has its own listing rule, reputation refuses a whole
// name, and an unavailable advisory check is transient.
var ListedGates = []string{policy.GateGovernance, policy.GateAdvisory, policy.GateLicense}

// Entry is an indexed refusal.
type Entry struct {
	ID             string
	TenantID       string
	Ecosystem      string
	Name           string
	Version        string
	Path           string
	Gate           string
	Decision       string
	Reasons        []string
	References     []string
	FirstBlockedAt time.Time
	LastBlockedAt  time.Time
	BlockCount     int64
	Status         string
	ResolvedAt     *time.Time
	AvailableAt    *time.Time
}

// Filter narrows List. Empty slices match everything.
type Filter struct {
	Statuses   []string
	Gates      []string
	Decisions  []string
	Ecosystems []string
	// Q matches a substring of the package name.
	Q      string
	Cursor string
	Limit  int
}

// Page is one page of List, newest refusal first.
type Page struct {
	Entries    []Entry
	NextCursor string
}

// Store persists the index.
type Store interface {
	// Upsert records e, adding count to the entry's block count and making
	// the entry active: a refusal means nothing excepted or resolved it.
	Upsert(ctx context.Context, e Event, count int64, at time.Time) error
	// MarkExcepted sets the tenant's entries for ecosystem/name in gates to
	// excepted (excepted true) or back to active (false). version "" covers
	// every version. Entries in other statuses are left alone.
	MarkExcepted(ctx context.Context, tenantID, ecosystem, name, version string, gates []string, excepted bool) error
	List(ctx context.Context, tenantID string, f Filter) (Page, error)
	// ListAcross is List over several tenants, such as an organization's.
	ListAcross(ctx context.Context, tenantIDs []string, f Filter) (Page, error)
	Get(ctx context.Context, tenantID, id string) (Entry, error)
	// ListOpen pages every tenant's active and excepted entries in gates,
	// by id, after the given id ("" starts).
	ListOpen(ctx context.Context, gates []string, afterID string, limit int) ([]Entry, error)
	// SetStatus moves an entry to status; resolved stamps resolved_at.
	SetStatus(ctx context.Context, tenantID, id, status string) (Entry, error)
	// PruneResolved deletes entries resolved before cutoff.
	PruneResolved(ctx context.Context, cutoff time.Time) (int64, error)
	// ActiveVersions lists the versions and files of one package a
	// ListedGates gate currently refuses for the tenant, for hiding them from
	// listings.
	ActiveVersions(ctx context.Context, tenantID, ecosystem, name string) ([]RefusedFile, error)
	// ResolveAged resolves every active entry whose AvailableAt has passed.
	ResolveAged(ctx context.Context, now time.Time) (int64, error)
	// TouchListed counts count more refused requests at at against the
	// package's active entries that listings hide (ListedGates).
	TouchListed(ctx context.Context, tenantID, ecosystem, name string, count int64, at time.Time) error
}

// Recheckers dispatches each entry to the first Rechecker evaluating its gate.
type Recheckers []Rechecker

func (rs Recheckers) Gates() []string {
	var gates []string
	for _, r := range rs {
		gates = append(gates, r.Gates()...)
	}
	return gates
}

func (rs Recheckers) Recheck(ctx context.Context, orgID string, e Entry) (string, error) {
	for _, r := range rs {
		if slices.Contains(r.Gates(), e.Gate) {
			return r.Recheck(ctx, orgID, e)
		}
	}
	return "", nil
}

// RefusedFile is one actively refused version or file of a package.
type RefusedFile struct {
	Version string
	Path    string
}

// Rechecker re-evaluates whether an entry's gate still refuses its artifact
// and whether an exception covers it, returning the status the entry should
// have, or "" when it can't tell (the entry is left as it is).
type Rechecker interface {
	Recheck(ctx context.Context, orgID string, e Entry) (status string, err error)
	// Gates lists the gates Recheck can evaluate.
	Gates() []string
}

// Recheck re-evaluates e and stores its new status, returning the entry as
// it now stands.
func Recheck(ctx context.Context, store Store, rechecker Rechecker, orgID string, e Entry) (Entry, error) {
	status, err := rechecker.Recheck(ctx, orgID, e)
	if err != nil {
		return e, err
	}
	if status == "" || status == e.Status {
		return e, nil
	}
	return store.SetStatus(ctx, e.TenantID, e.ID, status)
}

// recordInterval bounds how often one entry is written; refusals in
// between are counted and added on the next write.
const recordInterval = time.Minute

// Recorder writes refusals to a Store, coalescing repeats of the same
// entry so client retries cost one write a minute. It never fails the
// request that triggered it.
type Recorder struct {
	Store  Store
	Logger *slog.Logger

	mu      sync.Mutex
	pending map[key]*pendingEntry
	now     func() time.Time
}

type key struct {
	tenantID, ecosystem, name, version, path, gate string
}

type pendingEntry struct {
	lastWrite time.Time
	count     int64
}

// NewRecorder builds a Recorder over store.
func NewRecorder(store Store, logger *slog.Logger) *Recorder {
	return &Recorder{Store: store, Logger: logger, pending: map[key]*pendingEntry{}, now: time.Now}
}

// Record indexes e, writing at most once per recordInterval per entry.
func (r *Recorder) Record(ctx context.Context, e Event) {
	if e.TenantID == "" || e.Decision == policy.Allow {
		return
	}
	k := key{e.TenantID, e.Ecosystem, e.Name, e.Version, e.Path, e.Gate}
	now := r.now()

	r.mu.Lock()
	p, ok := r.pending[k]
	if !ok {
		p = &pendingEntry{}
		r.pending[k] = p
	}
	p.count++
	if ok && now.Sub(p.lastWrite) < recordInterval {
		r.mu.Unlock()
		return
	}
	count := p.count
	p.count = 0
	p.lastWrite = now
	r.evictLocked(now)
	r.mu.Unlock()

	if err := r.Store.Upsert(context.WithoutCancel(ctx), e, count, now); err != nil && r.Logger != nil {
		r.Logger.WarnContext(ctx, "blockindex: record refusal", "tenant_id", e.TenantID, "ecosystem", e.Ecosystem,
			"name", e.Name, "gate", e.Gate, "err", err)
	}
}

// listingGate keys a package's listing requests apart from its per-file
// refusals in the Recorder's coalescing map.
const listingGate = "listing"

// RecordListing counts a package listing served with refused versions
// hidden as a refused request against those versions: a resolver that skips
// them never downloads, so the refusal would otherwise go uncounted. Writes
// are coalesced like Record's.
func (r *Recorder) RecordListing(ctx context.Context, tenantID, ecosystem, name string) {
	if tenantID == "" {
		return
	}
	k := key{tenantID, ecosystem, name, "", "", listingGate}
	now := r.now()

	r.mu.Lock()
	p, ok := r.pending[k]
	if !ok {
		p = &pendingEntry{}
		r.pending[k] = p
	}
	p.count++
	if ok && now.Sub(p.lastWrite) < recordInterval {
		r.mu.Unlock()
		return
	}
	count := p.count
	p.count = 0
	p.lastWrite = now
	r.evictLocked(now)
	r.mu.Unlock()

	if err := r.Store.TouchListed(context.WithoutCancel(ctx), tenantID, ecosystem, name, count, now); err != nil && r.Logger != nil {
		r.Logger.WarnContext(ctx, "blockindex: record listing", "tenant_id", tenantID, "ecosystem", ecosystem, "name", name, "err", err)
	}
}

// evictLocked drops entries idle for longer than recordInterval with
// nothing left to flush, keeping the map bounded by recent traffic.
func (r *Recorder) evictLocked(now time.Time) {
	if len(r.pending) < 1024 {
		return
	}
	for k, p := range r.pending {
		if p.count == 0 && now.Sub(p.lastWrite) >= recordInterval {
			delete(r.pending, k)
		}
	}
}
