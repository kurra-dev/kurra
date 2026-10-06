//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newOSVIngestExtension does nothing in the OSS build — proactive
// background OSV sync is an enterprise-only capability (internal/osv's
// data model and Store stay OSS-core regardless — see its package doc).
// A configured KURRA_OSV_PROACTIVE_ECOSYSTEMS is reported and ignored.
func newOSVIngestExtension(
	ctx context.Context,
	jobqueuePool *pgxpool.Pool,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	ecosystems []string,
	tp trace.TracerProvider,
	logger *slog.Logger,
) (stop func(context.Context) error, err error) {
	if len(ecosystems) > 0 {
		logger.WarnContext(ctx, "KURRA_OSV_PROACTIVE_ECOSYSTEMS is ignored: proactive OSV sync needs the enterprise build",
			"ecosystems", ecosystems)
	}
	return nil, nil
}
