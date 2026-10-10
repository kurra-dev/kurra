//go:build !enterprise

package main

import (
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newOSVBlockSweepExtension is a no-op in the OSS build — the sweep
// re-evaluates enterprise-only advisory block verdicts. Every parameter is
// accepted (matching the enterprise twin) and ignored.
func newOSVBlockSweepExtension(
	reg *jobqueue.Registry,
	database *bun.DB,
	catalogReader catalog.Reader,
	tenancyStore tenancy.Store,
	orgStore org.Store,
	osvStore osv.Store,
	resolver *advisory.Resolver,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	interval time.Duration,
	logger *slog.Logger,
	invalidator cache.BlocklistInvalidator,
) {
}
