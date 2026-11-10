// Package audit records compliance-relevant events: always as a
// structured stdout log line, and additionally through a durable Store
// (internal/audit/postgres's real implementation) wherever one is
// configured — see Logger.Record.
package audit

import (
	"context"
	"log/slog"
	"time"
)

// Event is a single audit-worthy occurrence.
type Event struct {
	Actor    string // authenticated identity (user, service token, ...)
	Action   string // e.g. "fetch", "block", "block-release"
	Artifact string // registry.Artifact.CacheKey(), when applicable
	// Detail is the free-text line older events carry. New events leave it
	// empty and put everything in Metadata; it stays so stored rows still
	// read back and verify.
	Detail string

	// Metadata is the event's context as JSON: the ids, names and values
	// the action touched (snake_case keys), "changes" (see Changes) for a
	// settings or policy write, "error" for a failure. Record adds the
	// request origin ("ip", "user_agent") from a context carrying
	// WithRequestOrigin. Values must survive a JSON round trip; Record
	// normalises them so the stored row hashes the same on read-back.
	Metadata map[string]any

	// TenantID scopes this Event to a tenant. Empty for an
	// organization-scoped or system-level Event that has no single
	// tenant — mirrors registry.Artifact.Version's "empty for X, Y"
	// doc-comment convention for an optional field.
	TenantID string
	// OrganizationID scopes this Event to an organization. Empty for a
	// tenant-scoped or system-level Event that has no single
	// organization — same convention as TenantID above.
	OrganizationID string

	// CreatedAt is when this Event was persisted — zero-value on the
	// Event a caller passes into Record (the store assigns it), set on
	// every Event a Store.ListForTenant read returns.
	CreatedAt time.Time
	// ID is the store-assigned row identifier — same "zero on the
	// write path, set on the read path" convention as CreatedAt above.
	// Exists so a caller merging results from more than one
	// ListForTenant call (e.g. the api package's listMyActivityHandler,
	// aggregating across several tenants) can build a resume cursor for
	// any individual row, not just the last row of a page — see
	// pagination.Encode's doc for the (created_at, id) tuple this
	// package's own cursors already encode.
	ID string
}

// Filter narrows Store.ListForTenant's results. Cursor/Limit are the
// same keyset-pagination convention as advisory.TenantAdvisoryFilter;
// Limit <= 0 means the implementation's own default page size.
type Filter struct {
	// Actor narrows results to one identity's own events — the personal
	// activity feed on the Account screen (see the api package's
	// listMyActivityHandler) sets this to the caller's own user id.
	// Empty means every actor, the tenant-wide audit-trail's own read
	// path (listAuditEventsHandler) never sets it.
	Actor string
	// Action narrows results to one exact Event.Action value — see
	// actions.go for the known values a caller can filter by. Empty
	// means every action.
	Action string
	// Actors/Actions are the multi-value counterparts of Actor/Action,
	// with IN semantics: a row matches when its actor (action) is any
	// listed value. Combined with the singular field (both are honoured,
	// deduplicated) via ActorSet/ActionSet; empty means no narrowing.
	Actors  []string
	Actions []string
	// From/To bound Event.CreatedAt (inclusive both ends). Zero value
	// means unbounded on that side, same "zero means unset" convention
	// Cursor/Limit already use here.
	From, To time.Time
	Cursor   string
	Limit    int
}

// ActorSet returns Actor plus Actors, deduplicated, empty values dropped.
// Empty result means no actor narrowing.
func (f Filter) ActorSet() []string { return mergeSet(f.Actor, f.Actors) }

// ActionSet is ActorSet's counterpart for Action/Actions.
func (f Filter) ActionSet() []string { return mergeSet(f.Action, f.Actions) }

func mergeSet(one string, many []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range append([]string{one}, many...) {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// Page is one page of Store.ListForTenant's results.
type Page struct {
	Rows       []Event
	NextCursor string
	HasMore    bool
}

// Store is the durable sink Logger optionally writes an Event through,
// in addition to (never instead of) the structured log line Record
// always emits. Records are insert-only/immutable by construction: this
// interface has no update or delete method, and no implementation
// should add one — ListForTenant is a read, not a mutation, so adding it
// here doesn't compromise that framing.
type Store interface {
	Record(ctx context.Context, e Event) error
	// ListForTenant keyset-paginates tenantID's audit trail, newest
	// first (created_at DESC) — the useful default for a compliance/
	// audit review UI, unlike advisory.Store.ListForTenant's oldest-
	// first walk.
	ListForTenant(ctx context.Context, tenantID string, filter Filter) (Page, error)
	// ListDistinctActions returns every distinct Event.Action value
	// among rows tenantID's audit trail holds matching filter's
	// Actor/From/To (Action/Cursor/Limit are ignored — this answers
	// "what actions COULD I filter by", not a page of rows), sorted
	// ascending. Backs the Account screen's Activity-tab action
	// dropdown: populated from what actually happened, so it never
	// offers an option with zero matching rows and needs no hardcoded
	// list kept in sync with every module (including enterprise/)
	// that calls Record with its own Action values.
	ListDistinctActions(ctx context.Context, tenantID string, filter Filter) ([]string, error)
	// ListForOrganization keyset-paginates orgID's organization-scoped
	// audit trail, newest first — the counterpart to ListForTenant for
	// events with no single tenant (organization rename/delete, org
	// settings updates: see Event.TenantID's own doc on why those are
	// empty). Never returns a tenant-scoped event just because that
	// tenant happens to belong to orgID — this is "events about the
	// organization itself," not "every event under any of its tenants."
	ListForOrganization(ctx context.Context, orgID string, filter Filter) (Page, error)
	// ListForOrgTenants keyset-paginates every audit event across every
	// tenant in tenantIDs, plus organizationID's own organization-scoped
	// events (see ListForOrganization) when includeOrgLevel is true —
	// the "everything relevant to this organization" aggregate the
	// org-wide Activity feed needs (as opposed to ListForOrganization
	// alone, which deliberately excludes every tenant-scoped event).
	// One ordered scan (tenant_id IN tenantIDs, OR'd with organization-
	// level rows), not a per-tenant merge: unlike
	// me_self_service.go's own listMyActivityHandler (which merges N
	// independently-cursored ListForTenant calls because a personal
	// feed's tenant set is "wherever this identity has an account" and
	// isn't expressible as one WHERE clause up front), an org-wide
	// feed's tenant set is exactly "every live tenant of this org" (or
	// one, once the caller applies its own tenant filter) — a plain
	// tenant_id IN (...), so the same (created_at, id) keyset cursor
	// ListForTenant/ListForOrganization already use works unchanged.
	ListForOrgTenants(ctx context.Context, organizationID string, tenantIDs []string, includeOrgLevel bool, filter Filter) (Page, error)
	// ListDistinctActionsForOrgTenants is ListDistinctActions'
	// counterpart for the ListForOrgTenants aggregate — backs the
	// org-wide feed's action-filter dropdown the same
	// never-hardcoded-list way ListDistinctActions backs the personal
	// feed's.
	ListDistinctActionsForOrgTenants(ctx context.Context, organizationID string, tenantIDs []string, includeOrgLevel bool, filter Filter) ([]string, error)
}

// Logger records Events. The default implementation writes structured logs;
// swap it out (or wrap it) once a durable audit sink exists.
type Logger struct {
	slog  *slog.Logger
	store Store
	// timeout bounds one store write; zero means writeTimeout.
	timeout time.Duration
}

// NewLogger returns a Logger that writes structured JSON audit records via
// the given slog.Logger. Pass slog.Default() unless the caller has a
// dedicated audit sink. store is the durable sink Record additionally
// writes to; pass nil to keep today's stdout-only behavior.
func NewLogger(base *slog.Logger, store Store) *Logger {
	return &Logger{slog: base, store: store}
}

// Record logs an audit Event, then, if a durable Store is configured,
// persists it there too. The store write's error is returned as-is (nil
// when no store is configured) rather than swallowed here — callers are
// responsible for handling it, same as usage.Store.RecordRequest's
// callers already do (see internal/api/gateway.go). The store write is
// detached from the caller's cancellation and deadline (see Detach): a
// client that disconnects after the audited action committed does not
// lose the record.
func (l *Logger) Record(ctx context.Context, e Event) error {
	e.Metadata = withOrigin(ctx, e.Metadata)
	e.Metadata = normalizeMetadata(e.Metadata)
	attrs := []slog.Attr{
		slog.String("actor", e.Actor),
		slog.String("action", e.Action),
		slog.String("artifact", e.Artifact),
		slog.String("tenant_id", e.TenantID),
		slog.String("organization_id", e.OrganizationID),
		slog.Any("metadata", e.Metadata),
	}
	if e.Detail != "" {
		attrs = append(attrs, slog.String("detail", e.Detail))
	}
	l.slog.LogAttrs(ctx, slog.LevelInfo, "audit", attrs...)
	if l.store == nil {
		return nil
	}
	d := l.timeout
	if d == 0 {
		d = writeTimeout
	}
	ctx, cancel := detach(ctx, d)
	defer cancel()
	if err := l.store.Record(ctx, e); err != nil {
		l.slog.LogAttrs(ctx, slog.LevelError, "audit write failed",
			slog.String("actor", e.Actor),
			slog.String("action", e.Action),
			slog.String("tenant_id", e.TenantID),
			slog.String("organization_id", e.OrganizationID),
			slog.Any("error", err),
		)
		return err
	}
	return nil
}
