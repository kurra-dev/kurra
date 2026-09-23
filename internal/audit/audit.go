// Package audit records compliance-relevant events: always as a
// structured stdout log line, and additionally through a durable Store
// (internal/audit/postgres's real implementation) wherever one is
// configured — see Logger.Record.
package audit

import (
	"context"
	"log/slog"
)

// Event is a single audit-worthy occurrence.
type Event struct {
	Actor    string // authenticated identity (user, service token, ...)
	Action   string // e.g. "fetch", "block", "quarantine-release"
	Artifact string // registry.Artifact.CacheKey(), when applicable
	Detail   string

	// TenantID scopes this Event to a tenant. Empty for an
	// organization-scoped or system-level Event that has no single
	// tenant — mirrors registry.Artifact.Version's "empty for X, Y"
	// doc-comment convention for an optional field.
	TenantID string
	// OrganizationID scopes this Event to an organization. Empty for a
	// tenant-scoped or system-level Event that has no single
	// organization — same convention as TenantID above.
	OrganizationID string
}

// Store is the durable sink Logger optionally writes an Event through,
// in addition to (never instead of) the structured log line Record
// always emits. Records are insert-only/immutable by construction: this
// interface has no update or delete method, and no implementation
// should add one.
type Store interface {
	Record(ctx context.Context, e Event) error
}

// Logger records Events. The default implementation writes structured logs;
// swap it out (or wrap it) once a durable audit sink exists.
type Logger struct {
	slog  *slog.Logger
	store Store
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
// callers already do (see internal/api/gateway.go).
func (l *Logger) Record(ctx context.Context, e Event) error {
	l.slog.LogAttrs(ctx, slog.LevelInfo, "audit",
		slog.String("actor", e.Actor),
		slog.String("action", e.Action),
		slog.String("artifact", e.Artifact),
		slog.String("detail", e.Detail),
		slog.String("tenant_id", e.TenantID),
		slog.String("organization_id", e.OrganizationID),
	)
	if l.store == nil {
		return nil
	}
	return l.store.Record(ctx, e)
}
