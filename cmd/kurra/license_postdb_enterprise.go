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
		auditLogger.Record(ctx, audit.Event{
			Actor: "system", Action: "license.state.reject",
			Detail: "startup refused: " + err.Error(),
		})
		os.Exit(exitInvalidLicense)
	}
	auditLogger.Record(ctx, audit.Event{
		Actor: "system", Action: "license.state.verify",
		Detail: "license_id=" + lc.LicenseID(),
	})
}
