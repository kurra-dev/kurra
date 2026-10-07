//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newOSVIngestExtension does nothing in the OSS build — proactive
// background OSV sync is an enterprise-only capability (internal/osv's
// data model and Store stay OSS-core regardless — see its package doc).
// A configured KURRA_OSV_PROACTIVE_ECOSYSTEMS is reported and ignored.
func newOSVIngestExtension(
	reg *jobqueue.Registry,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	ecosystems []string,
	logger *slog.Logger,
) {
	if len(ecosystems) > 0 {
		logger.Warn("KURRA_OSV_PROACTIVE_ECOSYSTEMS is ignored: proactive OSV sync needs the enterprise build",
			"ecosystems", ecosystems)
	}
}
