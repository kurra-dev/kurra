// Package audit records the events compliance controls depend on: every
// artifact fetch, cache hit, and policy verdict. Structured logging via
// log/slog today; expected to gain a durable sink (e.g. a Postgres table or
// an append-only log shipped off-host) before this is production-ready,
// since compliance audit trails must outlive the process.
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
}

// Logger records Events. The default implementation writes structured logs;
// swap it out (or wrap it) once a durable audit sink exists.
type Logger struct {
	slog *slog.Logger
}

// NewLogger returns a Logger that writes structured JSON audit records via
// the given slog.Logger. Pass slog.Default() unless the caller has a
// dedicated audit sink.
func NewLogger(base *slog.Logger) *Logger {
	return &Logger{slog: base}
}

// Record logs an audit Event.
func (l *Logger) Record(ctx context.Context, e Event) {
	l.slog.LogAttrs(ctx, slog.LevelInfo, "audit",
		slog.String("actor", e.Actor),
		slog.String("action", e.Action),
		slog.String("artifact", e.Artifact),
		slog.String("detail", e.Detail),
	)
}
