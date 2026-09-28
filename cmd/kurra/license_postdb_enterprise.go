//go:build enterprise

package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/license"
	licensepg "github.com/kurra-dev/kurra/enterprise/license/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// exitInvalidLicense is a dedicated exit code (EX_CONFIG, the BSD
// sysexits convention kurra's other startup config-validation failures
// already follow in spirit via log.Fatalf) so an orchestrator's restart
// policy can tell "your license is broken, fix your config" apart from a
// generic crash-loop. Lives here rather than entitlement_enterprise.go
// (which now excludes itself under `enterprise,saas` — see that file's
// doc) because this file, unlike that one, compiles under plain
// `enterprise` regardless of `saas`, and is the only other user of this
// constant.
const exitInvalidLicense = 78

// verifyLicensePostDB runs the two license checks that need a real
// database — clock-rollback detection and the cached revocation status,
// via license.Checker.VerifyState — right after db.Migrate succeeds, the
// earliest point either check can run. See the licensing design's
// "Defensive mechanisms" section for why these can't be part of the
// pre-DB fast check in newEntitlementChecker.
//
// A no-op when checker isn't a *license.Checker with an actual verified
// license (the unset-KURRA_LICENSE_FILE case, entitlement.Static{}-
// equivalent) — nothing to check state against.
func verifyLicensePostDB(ctx context.Context, database *bun.DB, checker entitlement.Checker, auditLogger *audit.Logger) {
	lc, ok := checker.(*license.Checker)
	if !ok || lc.LicenseID() == "" {
		return
	}
	store := licensepg.New(database)
	if err := lc.VerifyState(ctx, store); err != nil {
		slog.Error("kurra-enterprise: refusing to start — license state check failed", "err", err)
		// No TenantID/OrganizationID: startup-time, deployment-wide
		// license verification, before any request/tenant context
		// exists.
		if err := auditLogger.Record(ctx, audit.Event{
			Actor: "system", Action: audit.ActionLicenseStateReject,
			Detail: "startup refused: " + err.Error(),
		}); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
		os.Exit(exitInvalidLicense)
	}
	// No TenantID/OrganizationID: same reasoning as the reject case above.
	if err := auditLogger.Record(ctx, audit.Event{
		Actor: "system", Action: audit.ActionLicenseStateVerify,
		Detail: "license_id=" + lc.LicenseID(),
	}); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}
