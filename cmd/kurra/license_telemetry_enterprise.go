//go:build enterprise

package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/license"
	licensepg "github.com/kurra-dev/kurra/enterprise/license/postgres"
	"github.com/kurra-dev/kurra/enterprise/licensetelemetry"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newLicenseTelemetryRunner builds the optional check-in client described
// in the licensing design, returning a function the caller runs in its
// own goroutine (mirroring newSBOMExtension's shape elsewhere in this
// package, minus a stop func — licensetelemetry.Client.Run already exits
// cleanly the moment ctx is canceled, with no in-flight state worth
// draining). Returns nil — nothing to run — when telemetry isn't enabled
// or there's no license to report on.
//
// KURRA_LICENSE_TELEMETRY defaults to "disabled": see
// enterprise/licensetelemetry's package doc for why this deliberately
// deviates from the licensing design's "default on" recommendation —
// there is no real kurra-dev check-in endpoint to report to yet.
func newLicenseTelemetryRunner(cfg config.Config, database *bun.DB, checker entitlement.Checker, logger *slog.Logger, auditLogger *audit.Logger) func(ctx context.Context) {
	if os.Getenv("KURRA_LICENSE_TELEMETRY") != "enabled" {
		return nil
	}
	lc, ok := checker.(*license.Checker)
	if !ok || lc.LicenseID() == "" {
		slog.Info("kurra-enterprise: KURRA_LICENSE_TELEMETRY=enabled but no license is loaded — nothing to report on")
		return nil
	}

	client := &licensetelemetry.Client{
		Endpoint:    os.Getenv("KURRA_LICENSE_TELEMETRY_ENDPOINT"), // "" -> licensetelemetry.DefaultEndpoint
		Checker:     lc,
		StateStore:  licensepg.New(database),
		Logger:      logger,
		AuditLogger: auditLogger,
		// No ldflags version-stamping yet — see main.go's
		// observability.Setup call, which hardcodes the same "dev"
		// placeholder for the same reason.
		KurraVersion: "dev",
	}
	slog.Info("kurra-enterprise: license telemetry check-in enabled", "endpoint", client.Endpoint)
	return client.Run
}
