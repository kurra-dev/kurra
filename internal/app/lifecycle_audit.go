package app

import (
	"context"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/audit"
)

// recordLifecycle writes a deployment-level start/stop audit event: no
// tenant or organization, so it lands in the system chain. The write is
// detached from ctx (the stop event runs after the signal context is
// cancelled) and bounded by the audit logger. A failed write is logged,
// never fatal — it must not block startup or hold up shutdown.
func recordLifecycle(ctx context.Context, auditLogger *audit.Logger, action, ver string) {
	if err := auditLogger.Record(ctx, audit.Event{
		Actor:    "system",
		Action:   action,
		Detail:   "kurra " + ver,
		Metadata: map[string]any{"version": ver},
	}); err != nil {
		slog.WarnContext(ctx, "audit record failed", "action", action, "err", err)
	}
}
