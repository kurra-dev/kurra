package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
)

// lifecycleAuditTimeout bounds the stop event's write, which runs after the
// signal context is already cancelled.
const lifecycleAuditTimeout = 5 * time.Second

// recordLifecycle writes a deployment-level start/stop audit event: no
// tenant or organization, so it lands in the system chain. A failed write is
// logged, never fatal — it must not block startup or hold up shutdown.
func recordLifecycle(ctx context.Context, auditLogger *audit.Logger, action, ver string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lifecycleAuditTimeout)
	defer cancel()
	if err := auditLogger.Record(ctx, audit.Event{
		Actor:    "system",
		Action:   action,
		Detail:   "kurra " + ver,
		Metadata: map[string]any{"version": ver},
	}); err != nil {
		slog.WarnContext(ctx, "audit record failed", "action", action, "err", err)
	}
}
