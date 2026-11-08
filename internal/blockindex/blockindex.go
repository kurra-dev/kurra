// Package blockindex records artifacts a gate refused for a tenant. A refused
// pull is stopped before anything is fetched, so it never reaches the
// catalog; this index is what lets the UI list blocked
// packages and lets later checks act on them.
package blockindex

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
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
	TenantID  string
	Ecosystem string
	Name      string
	Version   string
	Path      string
	Gate      string
	// Decision is the gate's verdict; only a block is recorded.
	Decision   policy.Decision
	Reasons    []string
	References []string
	// AvailableAt is when a version refused for its release age clears the
	// policy; nil when unknown or not age-related.
	AvailableAt *time.Time
	// BlockedBy is the user who set a manual block; empty for an automated
	// gate or when nobody is recorded.
	BlockedBy string
	// Backlog marks a write that only adds refusals counted earlier (a
	// coalesced flush). It must not reactivate an entry: an exception or a
	// resolution that came after those refusals still stands.
	Backlog bool
}

// Causes of an entry leaving active, recorded as Entry.Resolution.
const (
	// CauseBlockRemoved: the manual block was cleared.
	CauseBlockRemoved = "block_removed"
	// CauseException: an exception was set for the artifact.
	CauseException = "exception"
	// CauseRecheck: a re-check found the artifact no longer refused, or
	// covered by an exception.
	CauseRecheck = "recheck"
	// CauseReleaseAge: the minimum release age passed.
	CauseReleaseAge = "release_age"
)

// Change says what moved entries out of active and who did it.
type Change struct {
	// By is the actor (auth.Principal.Actor) whose action it was; empty
	// when the system did it.
	By    string
	Cause string
}

// ListedGates are the gates whose refusals mark a version in package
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
	Reasons        []string
	References     []string
	FirstBlockedAt time.Time
	LastBlockedAt  time.Time
	// BlockCount counts refused downloads.
	BlockCount  int64
	Status      string
	ResolvedAt  *time.Time
	AvailableAt *time.Time
	// BlockedBy is the user who set a manual block, and BlockedByName their
	// email; empty for an automated gate or an entry recorded before
	// blockers were.
	BlockedBy     string
	BlockedByName string
	// ResolvedBy is the actor whose action resolved or excepted the entry,
	// and ResolvedByName their display name when known; empty when the
	// system did it or nobody was recorded. Resolution is the Cause*; empty
	// while active and on entries changed before causes were recorded.
	ResolvedBy     string
	ResolvedByName string
	Resolution     string
}

// Filter narrows List. Empty slices match everything.
type Filter struct {
	Statuses   []string
	Gates      []string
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
	// the entry active: a refusal means nothing excepted or resolved it. A
	// Backlog event keeps the status of an existing entry.
	Upsert(ctx context.Context, e Event, count int64, at time.Time) error
	// Resolve sets the tenant's active and excepted entries for
	// ecosystem/name in gates to resolved, for a refusal that has been
	// lifted, recording ch. version "" covers every version. A later
	// refusal makes an entry active again.
	Resolve(ctx context.Context, tenantID, ecosystem, name, version string, gates []string, ch Change) error
	// MarkExcepted sets the tenant's entries for ecosystem/name in gates to
	// excepted (excepted true), recording ch, or back to active (false).
	// version "" covers every version. Entries in other statuses are left
	// alone.
	MarkExcepted(ctx context.Context, tenantID, ecosystem, name, version string, gates []string, excepted bool, ch Change) error
	List(ctx context.Context, tenantID string, f Filter) (Page, error)
	// ListAcross is List over several tenants, such as an organization's.
	ListAcross(ctx context.Context, tenantIDs []string, f Filter) (Page, error)
	Get(ctx context.Context, tenantID, id string) (Entry, error)
	// ListOpen pages every tenant's active and excepted entries in gates,
	// by id, after the given id ("" starts).
	ListOpen(ctx context.Context, gates []string, afterID string, limit int) ([]Entry, error)
	// SetStatus moves an entry to status; resolved stamps resolved_at. ch is
	// recorded for resolved and excepted, and cleared for active.
	SetStatus(ctx context.Context, tenantID, id, status string, ch Change) (Entry, error)
	// PruneResolved deletes entries resolved before cutoff.
	PruneResolved(ctx context.Context, cutoff time.Time) (int64, error)
	// ActiveVersions lists the versions and files of one package a
	// ListedGates gate currently refuses for the tenant, with what the gates
	// said, for marking them in listings.
	ActiveVersions(ctx context.Context, tenantID, ecosystem, name string) ([]RefusedFile, error)
	// ResolveAged resolves every active entry whose AvailableAt has passed,
	// with CauseReleaseAge.
	ResolveAged(ctx context.Context, now time.Time) (int64, error)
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
	// Reasons and References are what the refusing gates said, as in Entry.
	Reasons    []string
	References []string
}

// RefusedVersion is one actively refused version of a named package.
type RefusedVersion struct {
	Name    string
	Version string
}

// EcosystemLister is an optional extension of the store: every version of any
// package in an ecosystem that a ListedGates gate currently refuses for the
// tenant. A repository-wide index, which lists many packages at once, hides
// refused versions with it.
type EcosystemLister interface {
	ActiveVersionsByEcosystem(ctx context.Context, tenantID, ecosystem string) ([]RefusedVersion, error)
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
// it now stands. by is the actor who asked for the re-check; empty for the
// system.
func Recheck(ctx context.Context, store Store, rechecker Rechecker, orgID string, e Entry, by string) (Entry, error) {
	status, err := rechecker.Recheck(ctx, orgID, e)
	if err != nil {
		return e, err
	}
	if status == "" || status == e.Status {
		return e, nil
	}
	return store.SetStatus(ctx, e.TenantID, e.ID, status, Change{By: by, Cause: CauseRecheck})
}

// recordInterval bounds how often one entry is written; refusals in
// between are counted and added on the next write.
const recordInterval = time.Minute

// Recorder writes refusals to a Store, coalescing repeats of the same entry
// so client retries cost one write a minute; Run writes the counts held back
// in between, so every refused request is counted. It never fails the
// request that triggered it.
type Recorder struct {
	Store  Store
	Logger *slog.Logger

	mu      sync.Mutex
	pending map[key]*pendingEntry
	now     func() time.Time

	// writeTimeout bounds one store write, in nanoseconds; atomic so it can
	// change while the Recorder runs.
	writeTimeout atomic.Int64
}

type key struct {
	tenantID, ecosystem, name, version, path, gate string
}

type pendingEntry struct {
	lastWrite time.Time
	count     int64
	// event is the latest refusal, written with the held-back count.
	event Event
}

// FlushInterval is how often Run writes held-back counts.
const FlushInterval = 15 * time.Second

// defaultWriteTimeout bounds one store write, so a stuck database cannot hold
// a request, the periodic flush or a shutdown for ever.
const defaultWriteTimeout = 5 * time.Second

// NewRecorder builds a Recorder over store.
func NewRecorder(store Store, logger *slog.Logger) *Recorder {
	r := &Recorder{Store: store, Logger: logger, pending: map[key]*pendingEntry{}, now: time.Now}
	r.writeTimeout.Store(int64(defaultWriteTimeout))
	return r
}

// Record indexes e, writing at most once per recordInterval per entry.
func (r *Recorder) Record(ctx context.Context, e Event) {
	if e.TenantID == "" || e.Decision != policy.Block {
		return
	}
	if !policy.ValidGate(e.Gate) {
		// A gate missing from policy.Gates is a programming error; say so
		// rather than index a refusal nothing can filter or re-check.
		if r.Logger != nil {
			r.Logger.ErrorContext(ctx, "blockindex: refusal names an unknown gate", "gate", e.Gate,
				"tenant_id", e.TenantID, "ecosystem", e.Ecosystem, "name", e.Name)
		}
		return
	}
	r.add(ctx, key{e.TenantID, e.Ecosystem, e.Name, e.Version, e.Path, e.Gate}, e)
}

func (r *Recorder) add(ctx context.Context, k key, e Event) {
	now := r.now()
	r.mu.Lock()
	p, ok := r.pending[k]
	if !ok {
		p = &pendingEntry{}
		r.pending[k] = p
	}
	p.count++
	p.event = e
	if ok && now.Sub(p.lastWrite) < recordInterval {
		r.mu.Unlock()
		return
	}
	count := p.count
	p.count = 0
	p.lastWrite = now
	r.evictLocked(now)
	r.mu.Unlock()

	r.write(ctx, e, count, now)
}

func (r *Recorder) write(ctx context.Context, e Event, count int64, at time.Time) {
	// A refusal is recorded even when its request has ended, so the write
	// outlives ctx's cancellation and deadline; it is bounded on its own.
	timeout := time.Duration(r.writeTimeout.Load())
	if timeout <= 0 {
		timeout = defaultWriteTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := r.Store.Upsert(ctx, e, count, at); err != nil && r.Logger != nil {
		r.Logger.WarnContext(ctx, "blockindex: record refusal", "tenant_id", e.TenantID, "ecosystem", e.Ecosystem,
			"name", e.Name, "gate", e.Gate, "err", err)
	}
}

// Flush writes every count held back since its entry's last write.
func (r *Recorder) Flush(ctx context.Context) {
	type held struct {
		event Event
		count int64
	}
	now := r.now()
	var items []held
	r.mu.Lock()
	for _, p := range r.pending {
		if p.count > 0 {
			items = append(items, held{p.event, p.count})
			p.count = 0
			p.lastWrite = now
		}
	}
	r.mu.Unlock()
	for _, it := range items {
		it.event.Backlog = true
		r.write(ctx, it.event, it.count, now)
	}
}

// Run flushes held-back counts every FlushInterval until ctx ends, then once
// more.
func (r *Recorder) Run(ctx context.Context) {
	ticker := time.NewTicker(FlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			r.Flush(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
			r.Flush(ctx)
		}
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
