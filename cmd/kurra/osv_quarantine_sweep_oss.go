//go:build !enterprise

package main

import (
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newOSVQuarantineSweepExtension is a no-op in the OSS build — the
// proactive quarantine sweep it schedules re-evaluates verdicts
// enterprise/advisoryquarantine.Checker computes, itself an enterprise-
// only capability with nothing to evaluate in OSS. See the enterprise-
// tagged twin of this file. Every parameter is accepted (matching that
// twin's signature) and ignored.
func newOSVQuarantineSweepExtension(
	reg *jobqueue.Registry,
	database *bun.DB,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	osvStore osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	interval time.Duration,
	logger *slog.Logger,
) {
}
